package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/liken/machine"
)

// fakeReleaseStoreWatch replaces the inotify watch of the proving
// watch with a channel that the test sends on, because a real inotify
// reader blocks in a system call and stops the bubble's clock.
func fakeReleaseStoreWatch(t *testing.T) *releaseStoreWatches {
	t.Helper()
	w := &releaseStoreWatches{}
	original := watchReleaseStore
	watchReleaseStore = func(context.Context, string) (<-chan struct{}, error) {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.latest = make(chan struct{}, 1)
		w.opened++
		return w.latest, nil
	}
	t.Cleanup(func() { watchReleaseStore = original })
	return w
}

// releaseStoreWatches is each watch that the proving watch opened. The
// test acts on the latest.
type releaseStoreWatches struct {
	mu     sync.Mutex
	latest chan struct{}
	opened int
}

func (w *releaseStoreWatches) wake() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.latest <- struct{}{}
}

// end closes the latest watch, as the kernel does when the inotify
// queue overflows.
func (w *releaseStoreWatches) end() {
	w.mu.Lock()
	defer w.mu.Unlock()
	close(w.latest)
}

// The boot publishes the firmware facts before the promotion rewrites
// BootOrder and BootNext, so the watch must publish them again.
func TestThePromotionRepublishesTheFirmwareFacts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fakeReleaseStoreWatch(t)
		root := t.TempDir()
		// A trial boot of slot B, with BootOrder still on slot A first.
		dir := fakeFirmwareVars(t, map[string][]byte{
			"Boot0002":    encodeLoadOption(loadOption{attributes: loadOptionActive, description: "liken slot A"}),
			"Boot0003":    encodeLoadOption(loadOption{attributes: loadOptionActive, description: "liken slot B"}),
			"BootOrder":   u16le(0x0002, 0x0003),
			"BootCurrent": u16le(0x0003),
		})
		tree := machine.FactsTree{Dir: t.TempDir()}
		tree.WriteFirmware(firmwareFacts(dir, root))
		provenRelease(t, root, "0.2.0", "B")

		trial := machine.SystemRelease{Version: "0.2.0", Slot: "B"}
		provingWatch(efiActuator{dir: dir}, trial, root, tree, &trialRecovery{reboots: make(chan machine.RebootIntent, 1)})(t.Context())

		facts, err := tree.Read()
		if err != nil {
			t.Fatalf("reading the firmware facts: %v", err)
		}
		wantOrder := []string{"Boot0003 (liken slot B)", "Boot0002 (liken slot A)"}
		if !slices.Equal(facts.Firmware.BootOrder, wantOrder) {
			t.Errorf("status.firmware.bootOrder is %q, want the promoted slot first", facts.Firmware.BootOrder)
		}
		if want := "Boot0003 (liken slot B, pinned at the proven slot)"; facts.Firmware.BootNext != want {
			t.Errorf("status.firmware.bootNext is %q, want %q", facts.Firmware.BootNext, want)
		}
	})
}

// trialWatch is the proving watch of a trial of release 0.2.0 on slot
// B, run as a component of its own machine plane, over a store whose
// proven record is release 0.1.0 on slot A.
type trialWatch struct {
	releaseDisk
	plane   *machinePlane
	watches *releaseStoreWatches
	reboots chan machine.RebootIntent
	ended   chan error
}

func startTrialWatch(t *testing.T, reboots chan machine.RebootIntent) *trialWatch {
	t.Helper()
	w := &trialWatch{
		releaseDisk: stageB(t, "UEFI"),
		plane:       newMachinePlane(),
		watches:     fakeReleaseStoreWatch(t),
		reboots:     reboots,
		ended:       make(chan error, 1),
	}
	trial := w.tryB(t)
	watch := provingWatch(w.actuator(), trial, w.root, machine.FactsTree{Dir: t.TempDir()}, &trialRecovery{reboots: reboots})
	w.plane.start("the proving watch", func(ctx context.Context) error {
		err := watch(ctx)
		w.ended <- err
		return err
	})
	t.Cleanup(func() { w.plane.shutdown(time.Second) })
	return w
}

func (w *trialWatch) beforeDeadline(t *testing.T) {
	t.Helper()
	time.Sleep(provingTimeout - time.Second)
	synctest.Wait()
	if len(w.reboots) != 0 || len(w.ended) != 0 {
		t.Fatal("the proving watch ended or requested a reboot before the deadline")
	}
	w.checkBoot(t, "A", "A")
}

func TestTheWatchdogAsksForTheRebootAndReturns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startTrialWatch(t, make(chan machine.RebootIntent, 1))

		w.beforeDeadline(t)
		time.Sleep(time.Second)
		synctest.Wait()

		if len(w.reboots) != 1 {
			t.Fatalf("the watch sent %d reboot intents at provingTimeout, want 1", len(w.reboots))
		}
		if len(w.ended) != 1 {
			t.Fatal("the watch still runs after it asked for the reboot, want it to return")
		}
		// The supervisor reads the intent, stops k3s, and reboots, which
		// shuts the plane down. The watch has returned, so the shutdown
		// does not wait for it.
		if intent := <-w.reboots; intent.Reason != "release 0.2.0 on slot B was not promoted within 10m0s" {
			t.Fatalf("reboot reason is %q, want the proving timeout for 0.2.0 on B", intent.Reason)
		}
		started := time.Now()
		w.plane.shutdown(10 * time.Second)
		if waited := time.Since(started); waited != 0 {
			t.Errorf("the shutdown waited %s for the proving watch, want no wait", waited)
		}
		w.checkFallback(t)
	})
}

func TestTheWatchdogKeepsItsDeadlineWhenTheWatchStartsAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startTrialWatch(t, make(chan machine.RebootIntent, 1))
		time.Sleep(provingTimeout / 2)
		w.watches.end()
		synctest.Wait()

		time.Sleep(provingTimeout / 2)
		synctest.Wait()

		if w.watches.opened != 2 {
			t.Errorf("the watch opened the release store's watch %d times, want 2", w.watches.opened)
		}
		if len(w.reboots) != 1 {
			t.Errorf("the watch sent %d reboot intents at provingTimeout after the boot, want 1, because a new start of the watch keeps the deadline", len(w.reboots))
		}
	})
}

func TestTheWatchdogReturnsOnCancellationWhenTheChannelIsFull(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reboots := make(chan machine.RebootIntent, 1)
		reboots <- machine.RebootIntent{Reason: "an operator's reboot intent"}
		w := startTrialWatch(t, reboots)

		time.Sleep(provingTimeout)
		synctest.Wait()
		started := time.Now()
		w.plane.shutdown(10 * time.Second)

		if waited := time.Since(started); waited != 0 {
			t.Errorf("the shutdown waited %s for a watch blocked on a full channel, want no wait", waited)
		}
	})
}

func TestTheProvingWatchStopsWithNoRebootWhenTheTrialEnds(t *testing.T) {
	cases := []struct {
		name, next string
		end        func(t *testing.T, root string)
	}{
		{"withdrawn by a delete", "A", func(t *testing.T, root string) {
			if err := machine.SystemReleases(root).WithdrawStaged(); err != nil {
				t.Fatalf("withdrawing the trial: %v", err)
			}
		}},
		{"promoted", "B", func(t *testing.T, root string) {
			if err := machine.SystemReleases(root).Promote(); err != nil {
				t.Fatalf("promoting the trial: %v", err)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startTrialWatch(t, make(chan machine.RebootIntent, 1))
				w.beforeDeadline(t)

				c.end(t, w.root)
				w.watches.wake()
				synctest.Wait()

				if len(w.ended) != 1 {
					t.Fatal("the watch still runs after the trial ended, want it to return")
				}
				time.Sleep(2 * time.Second)
				synctest.Wait()
				w.ordinaryBoot(t, c.next, c.next)
				if len(w.reboots) != 0 {
					t.Errorf("the watch sent %d reboot intents after the trial ended, want none", len(w.reboots))
				}
			})
		})
	}
}

// The operator withdraws a trial with os.Remove, so the watch's mask
// must include IN_DELETE, or the withdrawal raises no event.
func TestTheReleaseStoreWatchWakesOnAWithdrawal(t *testing.T) {
	root := t.TempDir()
	stagedRelease(t, root, "0.2.0", "B")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	wake, err := watchReleaseStore(ctx, machine.SystemReleases(root).Dir())
	if err != nil {
		t.Fatalf("watching the release store: %v", err)
	}

	if err := os.Remove(filepath.Join(machine.SystemReleases(root).Dir(), "staged.yaml")); err != nil {
		t.Fatalf("withdrawing the trial: %v", err)
	}

	select {
	case <-wake:
	case <-ctx.Done():
		t.Fatal("the watch of the release store sent no event for a deleted record, want one")
	}
}

func TestTrialWatchFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		old := watchReleaseStore
		watchReleaseStore = func(context.Context, string) (<-chan struct{}, error) {
			return nil, os.ErrPermission
		}
		t.Cleanup(func() { watchReleaseStore = old })
		d := stageB(t, "UEFI")
		trial := d.tryB(t)
		p := newMachinePlane()
		defer p.shutdown(time.Second)
		reboots := make(chan machine.RebootIntent, 2)
		p.start("trial", provingWatch(d.actuator(), trial, d.root, machine.FactsTree{Dir: t.TempDir()}, &trialRecovery{reboots: reboots}))
		time.Sleep(provingTimeout)
		synctest.Wait()
		if len(reboots) != 1 {
			t.Errorf("received %d reboot requests at the deadline, want one", len(reboots))
		}
	})
}

func TestTrialRestaged(t *testing.T) {
	for _, tc := range []struct {
		name   string
		notify func(*releaseStoreWatches)
	}{
		{"on wake", (*releaseStoreWatches).wake},
		{"at expiry", func(*releaseStoreWatches) {}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startTrialWatch(t, make(chan machine.RebootIntent, 1))
				w.beforeDeadline(t)
				w.promoteB(t)
				stagedRelease(t, w.root, "0.3.0", "A")
				tc.notify(w.watches)
				time.Sleep(time.Second)
				synctest.Wait()
				if len(w.reboots) != 0 {
					t.Errorf("received %d reboot requests after promotion, want none", len(w.reboots))
				}
				w.checkBoot(t, "B", "B")
			})
		})
	}
}
