package main

import (
	"context"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const rackKey = "rack"

// desk has the mutes of a screen and the API server behind them. The test acts
// as studio-operator.
type desk struct {
	api     *fakeAPI
	network *fakeNetwork
	mutes   *mutes

	mu   sync.Mutex
	logs []string
}

func newDesk(t *testing.T) *desk {
	t.Helper()
	d := &desk{api: startFakeAPI(t)}
	d.network = &fakeNetwork{server: d.api.server}
	for _, name := range []string{rackKey, "stage"} {
		d.api.put(mixersKind, object{"metadata": object{"name": name}, "spec": object{}, "status": object{
			"model":     "Example 18",
			"inputs":    []any{object{"number": 1, "muted": false}, object{"number": 2, "muted": false}, object{"number": 3, "muted": false}, object{"number": 9, "muted": false}},
			"behringer": object{"aux": object{"muted": false}},
		}})
	}
	ctx, cancel := context.WithCancel(t.Context())
	var running sync.WaitGroup
	d.mutes = newMutes(ctx, &running, apiclient.New(apiservertest.Host, &http.Client{Transport: d.network}, ""), func() {}, func(line string) {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.logs = append(d.logs, line)
	})
	t.Cleanup(func() {
		cancel()
		running.Wait()
	})
	return d
}

func (d *desk) rack(t *testing.T) studio.Mixer {
	t.Helper()
	return stored[studio.Mixer](t, d.api, mixersKind, rackKey)
}

// look shows control what the watch has, and returns the faults.
func (d *desk) look(t *testing.T) []muteFault {
	t.Helper()
	d.mutes.look([]studio.Mixer{d.rack(t), stored[studio.Mixer](t, d.api, mixersKind, "stage")})
	return d.mutes.take()
}

// answers acts as studio-operator for every command on the rack.
func (d *desk) answers(t *testing.T, result, reason string) {
	t.Helper()
	results := object{}
	for input, command := range d.rack(t).Status.Commands.Mute {
		results[input] = object{"id": command.ID, "result": result, "reason": reason}
	}
	d.api.edit(mixersKind, rackKey, func(m object) { m["status"].(object)["results"] = object{"mute": results} })
}

func (d *desk) expectFaults(t *testing.T, want ...muteFault) {
	t.Helper()
	if got := d.look(t); !slices.EqualFunc(got, want, func(a, b muteFault) bool { return reflect.DeepEqual(a, b) }) {
		t.Errorf("the faults are %q, want %q", got, want)
	}
}

func (d *desk) expectNothingWaits(t *testing.T) {
	t.Helper()
	if len(d.mutes.presses) != 0 {
		t.Errorf("%d presses still wait", len(d.mutes.presses))
	}
}

func TestOneKeyMutesThreeMicrophonesWithOnePatch(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newDesk(t)
		pressed := time.Now()
		d.mutes.press(rackKey, []string{"1", "2", "3"}, true)
		synctest.Wait()
		got := d.rack(t).Status
		ids := map[string]bool{}
		for _, input := range []string{"1", "2", "3"} {
			command := got.Commands.Mute[input]
			ids[command.ID] = true
			if !command.Muted || !command.At.Equal(pressed) {
				t.Errorf("the command of the input %s is %+v", input, command)
			}
		}
		if len(ids) != 3 || len(got.Commands.Mute) != 3 || got.Model != "Example 18" {
			t.Errorf("the status is %+v", got)
		}
		if d.api.count("patch the status of mixers") != 1 || d.api.patchedBy[0] != partsFieldManager {
			t.Errorf("the requests are %q by %q", d.api.requests, d.api.patchedBy)
		}
		if muted, waits := d.mutes.wanted(rackKey, "2"); !muted || !waits {
			t.Error("the press isn't there before its result")
		}
		d.answers(t, studio.ResultConfirmed, "")
		d.expectFaults(t)
		d.expectNothingWaits(t)
		if _, waits := d.mutes.wanted(rackKey, "2"); waits {
			t.Error("the press still waits after its result")
		}
	})
}

func TestWhatBecomesOfAMute(t *testing.T) {
	t.Parallel()
	const (
		again   = "That didn't go through. Try again"
		tooLate = "Not sure that worked. Check the mixer"
	)
	fails := func(reason string) func(*testing.T, *desk) {
		return func(t *testing.T, d *desk) { d.answers(t, studio.ResultFailed, reason) }
	}
	nothing := func(*testing.T, *desk) {}
	cases := []struct {
		name   string
		before func(*desk)
		after  func(*testing.T, *desk)
		// at is when the screen says it.
		at   time.Duration
		want string
		// cause is what the log says, because the screen doesn't.
		cause string
	}{
		{"the mixer is off", func(*desk) {}, fails(studio.ReasonUnreachable), 0, "The mixer isn't responding", `studio-operator says "Unreachable"`},
		{"the mixer is silent", func(*desk) {}, fails(studio.ReasonNotConfirmed), 0, "Not sure that worked. Check the mixer", `studio-operator says "NotConfirmed"`},
		{"a wrong input", func(*desk) {}, fails(studio.ReasonUnknownInput), 0, "The mixer doesn't have that input", `studio-operator says "UnknownInput"`},
		{"a late command", func(*desk) {}, fails(studio.ReasonExpired), 0, again, `studio-operator says "Expired"`},
		{"a new reason", func(*desk) {}, fails("Locked"), 0, `That didn't work: studio-operator says "Locked"`, `studio-operator says "Locked"`},
		{"no studio-operator", func(*desk) {}, nothing, muteLimit, tooLate, "studio-operator didn't answer"},
		{"no permission", func(d *desk) { d.api.forbidden[mixersKind] = true }, func(_ *testing.T, d *desk) {
			d.api.change(func(a *fakeAPI) { a.forbidden[mixersKind] = false })
		}, 0, again, "the API server refused it with 403"},
		{"an old CRD", func(d *desk) { d.api.pruned = map[string]bool{"mixers commands": true} }, nothing, 0, "Update studio-operator to mute from here", "its CRD has no status.commands"},
		{"no API server", func(d *desk) { d.network.fail(syscall.ECONNREFUSED) }, nothing, muteLimit, again, "the API server didn't answer"},
		{"a fault of the API server", func(d *desk) { d.api.refusals = 1 }, nothing, muteLimit, again, "the API server didn't answer"},
		{"a lost answer", func(d *desk) { d.network.loseAnswers(true) }, nothing, muteLimit, tooLate, "studio-operator didn't answer"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := newDesk(t)
				c.before(d)
				d.mutes.press(rackKey, []string{"9"}, true)
				synctest.Wait()
				c.after(t, d)
				if c.at > 0 {
					d.expectFaults(t)
					wait(c.at - 1)
					d.expectFaults(t)
					wait(1)
				}
				got := d.look(t)
				if len(got) != 1 || !reflect.DeepEqual(got[0].inputs, []string{"9"}) || got[0].message != c.want {
					t.Errorf("the faults are %q, want %q", got, c.want)
				}
				d.expectNothingWaits(t)
				if log := strings.Join(d.logs, "\n"); !strings.Contains(log, c.cause) {
					t.Errorf("the log is %q, want the cause %q", log, c.cause)
				}
				for _, line := range d.logs {
					if strings.Contains(line, "9") {
						t.Errorf("the log names the input: %s", line)
					}
				}
			})
		})
	}
}

// The API server says which value it refuses, and that value has the input in
// its path.
func TestTheLogDoesNotSayWhichInputTheAPIServerRefused(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newDesk(t)
		d.network.reach(apiservertest.Start(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, `{"kind":"Status","message":"Mixer rack is invalid: status.commands.mute.9.at"}`, http.StatusUnprocessableEntity)
		})))
		d.mutes.press(rackKey, []string{"9"}, true)
		synctest.Wait()
		if want := []string{"muting at the Mixer rack: the API server refused it with 422"}; !slices.Equal(d.logs, want) {
			t.Errorf("the log is %q, want %q", d.logs, want)
		}
		d.expectFaults(t, muteFault{rackKey, []string{"9"}, "That didn't work: Mixer rack is invalid: status.commands.mute.9.at"})
	})
}

func TestAMixerThatIsGone(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newDesk(t)
		d.mutes.press("attic", []string{studio.AuxInputKey}, true)
		synctest.Wait()
		d.expectFaults(t, muteFault{"attic", []string{studio.AuxInputKey}, "There's no Mixer named attic"})
	})
}

// The second press replaces the first one, also when that one is still on its
// way.
func TestTwoQuickPressesOnOneInputEndWithTheSecond(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newDesk(t)
		d.mutes.press(rackKey, []string{"1", "9"}, true)
		synctest.Wait()
		d.mutes.press(rackKey, []string{"9"}, false)
		if muted, waits := d.mutes.wanted(rackKey, "9"); muted || !waits {
			t.Error("the second press isn't the one that counts")
		}
		synctest.Wait()
		got := d.rack(t).Status.Commands.Mute
		if got["9"].Muted || !got["1"].Muted {
			t.Errorf("the commands are %+v", got)
		}
		d.answers(t, studio.ResultFailed, studio.ReasonUnreachable)
		d.expectFaults(t,
			muteFault{rackKey, []string{"1"}, failedMute(studio.ReasonUnreachable)},
			muteFault{rackKey, []string{"9"}, failedMute(studio.ReasonUnreachable)})
	})
}

func TestPressesOnTwoMixersAndInputsAllArrive(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newDesk(t)
		d.mutes.press(rackKey, []string{"1"}, true)
		d.mutes.press("stage", []string{"1"}, true)
		d.mutes.press(rackKey, []string{studio.AuxInputKey}, true)
		synctest.Wait()
		stage := stored[studio.Mixer](t, d.api, mixersKind, "stage").Status.Commands.Mute
		if rack := d.rack(t).Status.Commands.Mute; len(rack) != 2 || len(stage) != 1 {
			t.Errorf("the rack has %v and the stage %v", rack, stage)
		}
	})
}

// A press that waited for the one before it would mute an input when nobody
// expects it any more.
func TestAMuteThatWaitedTooLongIsNeverSent(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := newDesk(t)
		d.network.loseAnswers(true)
		d.mutes.press(rackKey, []string{"1"}, true)
		synctest.Wait()
		d.mutes.press(rackKey, []string{"9"}, true)
		wait(muteLimit)
		d.network.loseAnswers(false)
		wait(muteLimit)
		d.look(t)
		d.expectNothingWaits(t)
		if got := d.api.count("patch the status of mixers"); got != 1 {
			t.Errorf("the API server got %d patches, want 1", got)
		}
	})
}

func TestTheMixerCountsWhenTheResultIsLost(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		act  func(object)
	}{
		{"an input", func(m object) { m["status"].(object)["inputs"].([]any)[3].(object)["muted"] = true }},
		{"another command", func(m object) {
			m["status"].(object)["commands"].(object)["mute"].(object)["9"] = object{"id": "another", "at": "2026-12-28T20:14:03Z", "muted": false}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := newDesk(t)
				d.mutes.press(rackKey, []string{"9"}, true)
				synctest.Wait()
				d.expectFaults(t)
				d.api.edit(mixersKind, rackKey, c.act)
				wait(muteLimit)
				d.expectFaults(t)
				d.expectNothingWaits(t)
			})
		})
	}
}
