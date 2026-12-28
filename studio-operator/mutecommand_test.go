package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/studio-operator/mixer"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// asks writes one command into the status of the rack, as a client's merge
// patch does. at is when somebody pressed the key.
func (w *world) asks(input, id string, at time.Time, muted bool) {
	w.api.change(func(a *fakeAPI) {
		object := clone(a.objects[studio.MixersPath]["rack"])
		merge(object, "status", "commands", "mute")[input] = studio.MuteCommand{ID: id, At: at, Muted: muted}
		a.store(studio.MixersPath, "rack", object, "MODIFIED")
	})
}

// merge returns the map at a path of an object, and creates what is missing.
func merge(object map[string]any, path ...string) map[string]any {
	for _, key := range path {
		next, found := object[key].(map[string]any)
		if !found {
			next = map[string]any{}
			object[key] = next
		}
		object = next
	}
	return object
}

// startRack runs the operator with one Mixer.
func startRack(t *testing.T) *world {
	w := newWorld(t)
	w.api.put(studio.MixersPath, rackMixer())
	w.run(t)
	return w
}

// expectResults checks every result in the status of the rack.
func (w *world) expectResults(t *testing.T, want map[string]studio.CommandResult) {
	t.Helper()
	got := w.api.mixer(t, "rack").Status.Results
	if got == nil {
		got = &studio.MixerResults{}
	}
	if !reflect.DeepEqual(got.Mute, want) {
		t.Errorf("the results are %+v, want %+v", got.Mute, want)
	}
}

func (w *world) expectMutes(t *testing.T, want ...string) {
	t.Helper()
	if got := w.mixer.Mutes(); !slices.Equal(got, want) {
		t.Errorf("the mixer received %q, want %q", got, want)
	}
}

func confirmed(id string) studio.CommandResult {
	return studio.CommandResult{ID: id, Result: studio.ResultConfirmed}
}

func failedFor(id, reason string) studio.CommandResult {
	return studio.CommandResult{ID: id, Result: studio.ResultFailed, Reason: reason}
}

func TestACommandMutesAnInputOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startRack(t)
		w.asks("9", "a", time.Now(), true)
		time.Sleep(time.Hour)
		synctest.Wait()
		w.expectMutes(t, "/ch/09/mix/on 0")
		w.expectResults(t, map[string]studio.CommandResult{"9": confirmed("a")})
		got := w.api.mixer(t, "rack").Status
		if !*got.Inputs[8].Muted {
			t.Errorf("input 9 is %+v, want it muted", got.Inputs[8])
		}
		if got.Commands.Mute["9"].ID != "a" {
			t.Errorf("the commands are %+v, want the one that somebody wrote", got.Commands)
		}
	})
}

// A pass that waits for a slow API server holds back no key. The result comes
// after the send, when the API server takes it.
func TestACommandDoesNotWaitForAPass(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startRack(t)
		w.api.change(func(a *fakeAPI) { a.statusDelay = 10 * time.Second })
		w.mixer.Set("/ch/02/config/name", "Snare")
		time.Sleep(time.Second)
		pressed := time.Now()
		w.asks("9", "a", pressed, true)
		synctest.Wait()
		if sent := w.mixer.Times("/ch/09/mix/on"); !slices.Contains(sent, pressed) {
			t.Errorf("the mixer received the switch at %v, want the mute at %v", sent, pressed)
		}
		w.expectMutes(t, "/ch/09/mix/on 0")
		w.expectResults(t, nil)
		time.Sleep(time.Minute)
		synctest.Wait()
		w.expectResults(t, map[string]studio.CommandResult{"9": confirmed("a")})
	})
}

func TestACommandThatIsNotSent(t *testing.T) {
	cases := []struct {
		name, input string
		age         time.Duration
		reason      string
	}{
		{"too old", "9", 5*time.Second + time.Millisecond, studio.ReasonExpired},
		{"from the future", "9", -5*time.Second - time.Millisecond, studio.ReasonExpired},
		{"an input that the mixer doesn't have", "17", 0, studio.ReasonUnknownInput},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startRack(t)
				w.asks(c.input, "a", time.Now().Add(-c.age), true)
				time.Sleep(time.Hour)
				synctest.Wait()
				w.expectMutes(t)
				w.expectResults(t, map[string]studio.CommandResult{c.input: failedFor("a", c.reason)})
			})
		})
	}
}

// The clocks of two machines differ a little.
func TestACommandWithinItsLifetimeIsSent(t *testing.T) {
	for _, age := range []time.Duration{studio.CommandLifetime, -studio.CommandLifetime} {
		t.Run(age.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startRack(t)
				w.asks("9", "a", time.Now().Add(-age), true)
				w.waitForIdle()
				w.expectMutes(t, "/ch/09/mix/on 0")
			})
		})
	}
}

// Another process can have sent it.
func TestACommandFromBeforeTheStartIsNotSent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(studio.MixersPath, rackMixer())
		w.asks("9", "a", time.Now(), true)
		w.run(t)
		w.expectMutes(t)
		w.expectResults(t, nil)
		w.asks("9", "b", time.Now(), true)
		w.waitForIdle()
		w.expectMutes(t, "/ch/09/mix/on 0")
		w.expectResults(t, map[string]studio.CommandResult{"9": confirmed("b")})
	})
}

func TestARepeatedIDIsNotSent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startRack(t)
		w.asks("9", "a", time.Now(), true)
		w.waitForIdle()
		w.asks("9", "a", time.Now(), false)
		w.waitForIdle()
		w.expectMutes(t, "/ch/09/mix/on 0")
	})
}

// A mic on each drum of a kit.
func TestThreeInputsAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startRack(t)
		pressed := time.Now()
		w.asks("1", "a", pressed, true)
		w.asks("2", "b", pressed, true)
		w.asks(studio.AuxInputKey, "c", pressed, true)
		synctest.Wait()
		got := w.mixer.Mutes()
		slices.Sort(got)
		if want := []string{"/ch/01/mix/on 0", "/ch/02/mix/on 0", "/rtn/aux/mix/on 0"}; !slices.Equal(got, want) {
			t.Errorf("the mixer received %q, want %q", got, want)
		}
		w.expectResults(t, map[string]studio.CommandResult{"1": confirmed("a"), "2": confirmed("b"), studio.AuxInputKey: confirmed("c")})
	})
}

func TestTwoQuickPressesOnOneInput(t *testing.T) {
	cases := []struct {
		name string
		// between is the time between the two presses.
		between time.Duration
	}{
		{"at once", 0}, {"a moment apart", 50 * time.Millisecond},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startRack(t)
				// The first press waits for an answer when the second comes.
				w.mixer.Drop("/ch/09/mix/on", 2)
				w.asks("9", "a", time.Now(), true)
				time.Sleep(c.between)
				w.asks("9", "b", time.Now(), false)
				time.Sleep(time.Hour)
				synctest.Wait()
				if got := w.mixer.Mutes(); len(got) == 0 || got[len(got)-1] != "/ch/09/mix/on 1" {
					t.Errorf("the mixer received %q, want the second press last", got)
				}
				w.expectResults(t, map[string]studio.CommandResult{"9": confirmed("b")})
				if got := w.api.mixer(t, "rack").Status.Inputs[8]; *got.Muted {
					t.Errorf("input 9 is %+v, want it open", got)
				}
			})
		})
	}
}

// silentDriver is a mixer that never answers a mute.
type silentDriver struct {
	mixer.Driver
	waiting atomic.Int64
}

func (d *silentDriver) Mute(ctx context.Context, _ string, _ bool) error {
	d.waiting.Add(1)
	defer d.waiting.Add(-1)
	<-ctx.Done()
	return ctx.Err()
}

// A driver sends nothing for a wait that has ended, so an older command can't
// reach the mixer after a newer one of the same input.
func TestANewerCommandEndsTheWaitOfTheOlderOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		driver := &silentDriver{}
		units := newMixerUnits(nil, func() {})
		units.set("rack", &mixerUnit{driver: driver, address: mixerAddress})
		commands := newMuteCommands(units, func() {})
		rack := rackMixer()
		commands.take(t.Context(), &rack)
		for _, step := range []struct {
			input, id string
			waiting   int64
		}{{"9", "a", 1}, {"10", "b", 2}, {"9", "c", 2}} {
			rack.Status.Commands = &studio.MixerCommands{Mute: map[string]studio.MuteCommand{step.input: {ID: step.id, At: time.Now(), Muted: true}}}
			commands.take(t.Context(), &rack)
			synctest.Wait()
			if got := driver.waiting.Load(); got != step.waiting {
				t.Errorf("after the command %s, %d commands wait, want %d", step.id, got, step.waiting)
			}
		}
		commands.forget("rack")
		commands.running.Wait()
	})
}

// The mixer applies the mute, and then somebody ends it with the button. The
// operator leaves the button alone.
func TestSomebodyPressesTheButtonAtTheSameMoment(t *testing.T) {
	const address = "/ch/09/mix/on"
	cases := []struct {
		name string
		// lapsed is true when the mixer sends the operator no changes.
		lapsed bool
		want   studio.CommandResult
	}{
		{"and the mixer reports both changes", false, confirmed("a")},
		{"and the mixer reports only the last state", true, failedFor("a", studio.ReasonNotConfirmed)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				if c.lapsed {
					w.mixer.Drop("/xremote", 1000)
				}
				w.api.put(studio.MixersPath, rackMixer())
				w.run(t)
				w.mixer.Before(address, func() {
					w.mixer.Before(address, func() { w.mixer.Set(address, 1) })
				})
				w.asks("9", "a", time.Now(), true)
				time.Sleep(time.Minute)
				synctest.Wait()
				w.expectMutes(t, address+" 0")
				w.expectResults(t, map[string]studio.CommandResult{"9": c.want})
				if got := w.api.mixer(t, "rack").Status.Inputs[8]; *got.Muted {
					t.Errorf("input 9 is %+v, want it open, as the button left it", got)
				}
			})
		})
	}
}

func TestTheMixerGoesAwayBeforeItAnswers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startRack(t)
		w.mixer.Before("/ch/09/mix/on", w.mixer.Off)
		w.asks("9", "a", time.Now(), true)
		time.Sleep(3 * time.Second)
		synctest.Wait()
		w.expectResults(t, map[string]studio.CommandResult{"9": failedFor("a", studio.ReasonUnreachable)})
		time.Sleep(time.Minute)
		w.mixer.On()
		time.Sleep(time.Hour)
		synctest.Wait()
		w.expectMutes(t, "/ch/09/mix/on 0")
		if got := w.api.mixer(t, "rack").Status.Inputs[8]; *got.Muted {
			t.Errorf("input 9 is %+v, want it open", got)
		}
	})
}

// The Mixer has no connection, because another one reads this address.
func TestAMixerWithNoConnectionOfItsOwnRefusesACommand(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		first := rackMixer()
		first.Metadata.Name = "first"
		w.api.put(studio.MixersPath, first)
		time.Sleep(time.Minute)
		w.api.put(studio.MixersPath, rackMixer())
		w.run(t)
		w.asks("9", "a", time.Now(), true)
		w.waitForIdle()
		w.expectMutes(t)
		w.expectResults(t, map[string]studio.CommandResult{"9": failedFor("a", studio.ReasonUnreachable)})
	})
}

// A result goes when its command does, so a status keeps no more results than
// commands.
func TestAResultGoesWithItsCommand(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startRack(t)
		w.asks("9", "a", time.Now(), true)
		w.waitForIdle()
		w.api.change(func(a *fakeAPI) {
			object := clone(a.objects[studio.MixersPath]["rack"])
			delete(merge(object, "status"), "commands")
			a.store(studio.MixersPath, "rack", object, "MODIFIED")
		})
		w.mixer.Set("/ch/02/mix/on", 0)
		w.waitForIdle()
		w.expectResults(t, nil)
		w.asks("10", "b", time.Now(), true)
		w.waitForIdle()
		w.expectResults(t, map[string]studio.CommandResult{"10": confirmed("b")})
	})
}

// A new Mixer with the name of a deleted one starts over.
func TestANewMixerWithAnOldNameStartsOver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startRack(t)
		w.asks("9", "a", time.Now(), true)
		w.waitForIdle()
		w.api.remove(studio.MixersPath, "rack")
		w.waitForIdle()
		w.api.put(studio.MixersPath, rackMixer())
		w.waitForIdle()
		w.asks("9", "a", time.Now(), false)
		w.waitForIdle()
		w.expectMutes(t, "/ch/09/mix/on 0", "/ch/09/mix/on 1")
		w.expectResults(t, map[string]studio.CommandResult{"9": confirmed("a")})
	})
}

// A write of a result that the API server refuses is tried again, and the mute
// isn't.
func TestARefusedResultIsWrittenLater(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startRack(t)
		w.api.change(func(a *fakeAPI) { a.refusals = 3 })
		w.asks("9", "a", time.Now(), true)
		time.Sleep(3 * retryDelay)
		synctest.Wait()
		w.expectMutes(t, "/ch/09/mix/on 0")
		w.expectResults(t, map[string]studio.CommandResult{"9": confirmed("a")})
	})
}

// captureStderr collects the log lines of the operator in a file, and returns
// a function that reads them.
func captureStderr(t *testing.T) func() string {
	t.Helper()
	log, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	saved := os.Stderr
	os.Stderr = log
	t.Cleanup(func() { os.Stderr = saved; _ = log.Close() })
	return func() string {
		written, err := os.ReadFile(log.Name())
		if err != nil {
			t.Fatal(err)
		}
		return string(written)
	}
}

// The keys can come from somebody who types a password. Neither an Event nor a
// log line says which input it was, whatever became of the command.
func TestNoEventAndNoLogLineIsAboutACommand(t *testing.T) {
	logged := captureStderr(t)
	synctest.Test(t, func(t *testing.T) {
		w := startRack(t)
		w.api.put(studio.StudiosPath, practiceRoom())
		w.waitForIdle()
		before := len(w.api.recorded.List())
		w.asks("9", "a", time.Now(), true)
		w.waitForIdle()
		w.asks("9", "b", time.Now(), false)
		w.waitForIdle()
		w.asks("17", "c", time.Now(), true)
		w.waitForIdle()
		w.asks("9", "d", time.Now().Add(-time.Minute), true)
		w.waitForIdle()
		w.mixer.Drop("/ch/09/mix/on", 1)
		w.asks("9", "e", time.Now(), true)
		time.Sleep(3 * time.Second)
		synctest.Wait()
		w.mixer.Set("/ch/10/mix/on", 0)
		w.waitForIdle()
		if got := w.api.recorded.List()[before:]; len(got) != 0 {
			t.Errorf("the operator posted %+v, want no Events", got)
		}
		w.expectResults(t, map[string]studio.CommandResult{"9": failedFor("e", studio.ReasonNotConfirmed), "17": failedFor("c", studio.ReasonUnknownInput)})
	})
	if got := strings.TrimSpace(logged()); got != "" {
		t.Errorf("the operator logged %q, want nothing", got)
	}
}
