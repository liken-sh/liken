package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/machine"
)

func clockLoop(t *testing.T) (*loop, *fakeFactsWatch) {
	t.Helper()
	isolatePass(t)
	writeAppliedSysctls(t)
	w := &fakeFactsWatch{wake: make(chan struct{}, 1), clock: make(chan struct{}, 1)}
	l, _ := testLoop(t, newPassAPI(), w)
	return l, w
}

func changeClock(t *testing.T, w *fakeFactsWatch) machine.TimeStatus {
	t.Helper()
	next := machine.TimeStatus{State: machine.TimeSynchronized, Stratum: 3, Source: "time.example.org", Offset: "±5ms"}
	if err := factsTree.WriteTime(next); err != nil {
		t.Fatal(err)
	}
	w.clock <- struct{}{}
	return next
}

func TestAClockChangeLeavesDiscoveryToTheOriginalBackstop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l, w := clockLoop(t)
		startLoop(t, l)
		synctest.Wait()
		time.Sleep(backstopEvery - time.Second)
		plugInSoundCard(t, draSysfsRoot)
		next := changeClock(t, w)
		synctest.Wait()

		m, err := l.objects.machine("node-1")
		if err != nil {
			t.Fatal(err)
		}
		if c := api.FindCondition(m.Status.Conditions, clockSynchronizedCondition); m.Status.Time != next || c == nil || c.Status != api.ConditionTrue {
			t.Fatalf("clock status = %+v, condition = %+v, want %+v and True", m.Status.Time, c, next)
		}
		body := loopMetrics(l)
		requireSeries(t, body, `liken_machine_passes_total{cause="facts"} 1`)
		requireSeries(t, body, `liken_work_total{domain="status"} 2`)
		requireSeries(t, body, `liken_work_total{domain="disks"} 1`)
		requireSeries(t, body, `liken_work_total{domain="devices"} 1`)

		time.Sleep(time.Second)
		synctest.Wait()
		if got := sliceDevices(t, l); !slices.Equal(got, []string{"pci-0000-00-1f-3"}) {
			t.Errorf("the backstop found %q, want the sound card", got)
		}
	})
}

func TestAClockChangeDoesNotConsumeAFullWake(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l, w := clockLoop(t)
		startLoop(t, l)
		synctest.Wait()

		plugInSoundCard(t, draSysfsRoot)
		next := changeClock(t, w)
		w.wake <- struct{}{}
		synctest.Wait()

		m, err := l.objects.machine("node-1")
		if err != nil {
			t.Fatal(err)
		}
		if got := sliceDevices(t, l); !slices.Equal(got, []string{"pci-0000-00-1f-3"}) || m.Status.Time != next {
			t.Errorf("the operator reported devices %q and clock %+v, want the sound card and %+v", got, m.Status.Time, next)
		}
	})
}

func TestAClockChangeAfterWatchRecoveryRunsAFullPass(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l, w := clockLoop(t)
		l.objects.recovered = new(atomic.Bool)
		startLoop(t, l)
		synctest.Wait()

		plugInSoundCard(t, draSysfsRoot)
		l.objects.recovered.Store(true)
		changeClock(t, w)
		synctest.Wait()

		if got := sliceDevices(t, l); !slices.Equal(got, []string{"pci-0000-00-1f-3"}) {
			t.Errorf("watch recovery published %q, want the sound card", got)
		}
	})
}

func TestAClockChangeCannotCancelAStatusRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l, w := clockLoop(t)
		refused := &refusingStatus{next: newPassAPI()}
		l.objects.client = testClient(t, refused)
		startLoop(t, l)
		synctest.Wait()

		changeClock(t, w)
		synctest.Wait()
		time.Sleep(2 * time.Second)
		synctest.Wait()

		if got := refused.gaps(); !slices.Equal(got, []time.Duration{0, 2 * time.Second}) {
			t.Errorf("status write delays = %v, want a full pass followed by its retry", got)
		}
	})
}

func TestAClockConflictDoesNotReplaceAnotherWritersStatus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, w := clockLoop(t)
		changeClock(t, w)
		fake := &conflictAPI{conflicts: 1, fresh: freshMachine(grantCondition(testNow))}
		client, recorder, recorded := recordingClient(t, fake.handler())
		r := &reader{client: client, recorder: recorder}
		before := freshMachine()
		before.Status.Phase = api.PhaseReady
		out := &passOutcome{}

		_, err := reportClock(r.observedBy(out), &before, nil)
		if !errors.Is(err, apiclient.ErrConflict) || fake.puts != 1 {
			t.Errorf("the clock update made %d writes and returned %v, want a single conflict", fake.puts, err)
		}
		if got := posted(recorded); len(got) != 0 {
			t.Errorf("the failed update posted %v", got)
		}
		if _, retry := new(retrySchedule).next(out, testNow); !retry {
			t.Error("a version conflict scheduled no retry")
		}
	})
}

func TestAClockChangePostsOnlyItsTransition(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l, w := clockLoop(t)
		client, recorder, recorded := recordingClient(t, newPassAPI())
		l.objects = &reader{client: client, recorder: recorder}
		startLoop(t, l)
		start := len(posted(recorded))

		changeClock(t, w)
		synctest.Wait()
		changeClock(t, w)

		want := []string{"Normal Synchronized: ClockSynchronized is True: The clock follows time.example.org at stratum 3, within ±5ms"}
		if got := posted(recorded)[start:]; !slices.Equal(got, want) {
			t.Errorf("the clock updates posted %q, want %q", got, want)
		}
	})
}

func TestAnUnchangedClockRepairsAStaleConditionOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		isolatePass(t)
		fake := &conflictAPI{}
		r := &reader{client: testClient(t, fake.handler())}
		m := freshMachine(clockCondition(machine.TimeStatus{State: machine.TimeUnsynchronized}))
		m.Status.Time = machine.TimeStatus{State: machine.TimeFreeRunning}
		if err := factsTree.WriteTime(m.Status.Time); err != nil {
			t.Fatal(err)
		}

		if _, err := reportClock(r, &m, nil); err != nil {
			t.Fatal(err)
		}
		if fake.published == nil {
			t.Fatal("the condition still reports an unsynchronized clock")
		}
		if c := api.FindCondition(fake.published.Status.Conditions, clockSynchronizedCondition); c == nil || c.Reason != "FreeRunning" {
			t.Fatalf("the clock condition is %+v, want FreeRunning", c)
		}
		if _, err := reportClock(r, fake.published, nil); err != nil {
			t.Fatal(err)
		}
		if fake.puts != 1 {
			t.Errorf("the operator wrote the status %d times, want one repair", fake.puts)
		}
	})
}

func TestAClockChangeWaitingAtTheBackstopNeedsAFullPassWithoutARepairWarning(t *testing.T) {
	clock := make(chan struct{}, 1)
	clock <- struct{}{}
	w := &factsWatch{clock: clock}

	cause, err := w.pending(causeBackstop)
	if err != nil || cause != causeFacts {
		t.Errorf("pending clock change at the backstop gave %q, %v, want a full facts pass", cause, err)
	}
}

func TestAnUnreadableClockReportsTheFactsFailureOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l, w := clockLoop(t)
		startLoop(t, l)
		synctest.Wait()
		if err := factsTree.WriteTime(machine.TimeStatus{State: machine.TimeFreeRunning}); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(factsTree.Dir, "time", "standing"), []byte("stratum=bad"), 0o600); err != nil {
			t.Fatal(err)
		}
		w.clock <- struct{}{}
		synctest.Wait()

		m, err := l.objects.machine("node-1")
		if err != nil {
			t.Fatal(err)
		}
		if c := api.FindCondition(m.Status.Conditions, "FactsPublished"); c == nil || c.Status != api.ConditionFalse {
			t.Errorf("invalid clock record left the facts condition at %+v", c)
		}
		body := loopMetrics(l)
		requireSeries(t, body, `liken_work_total{domain="facts"} 2`)
		requireSeries(t, body, `liken_work_total{domain="devices"} 2`)
	})
}

func TestAClockChangeOnAnUnsettledMachineRunsAFullPass(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*machine.Machine)
	}{
		{"a new spec", func(m *machine.Machine) { m.Metadata.Generation++ }},
		{"a new UID", func(m *machine.Machine) { m.Metadata.UID = "new" }},
		{"a Lost verdict", func(m *machine.Machine) { m.Status.Phase = api.PhaseLost }},
		{"a turn", func(m *machine.Machine) {
			m.Status.Conditions = append(m.Status.Conditions, grantCondition(testNow))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l, w := clockLoop(t)
				startLoop(t, l)
				synctest.Wait()
				plugInSoundCard(t, draSysfsRoot)
				m, err := l.objects.machine("node-1")
				if err != nil {
					t.Fatal(err)
				}
				tc.edit(m)
				body, _ := json.Marshal(m)
				if err := l.objects.client.RequestJSON(http.MethodPut, kubernetes.MachinesPath+"/node-1", body, nil); err != nil {
					t.Fatal(err)
				}

				changeClock(t, w)
				synctest.Wait()

				if got := sliceDevices(t, l); !slices.Equal(got, []string{"pci-0000-00-1f-3"}) {
					t.Errorf("the operator published %q, want the sound card", got)
				}
			})
		})
	}
}
