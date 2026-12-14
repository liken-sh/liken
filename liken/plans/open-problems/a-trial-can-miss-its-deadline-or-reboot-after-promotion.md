# A trial can miss its deadline or reboot after promotion

Open bugs, recorded on 2026-12-14. Unit tests reproduced the network
wait and the two watch failures on 2026-12-14.

The [rollback guide](../../docs/content/docs/guides/rollback.md)
promises a reboot if the new release fails to rejoin within ten
minutes. A one-shot boot selects the trial slot once. Returning to
the proven slot still takes a reset. A wait for Wi-Fi can keep the
timer from starting, and a failed watch can keep it from firing.

The reverse can happen too. If the operator promotes B and stages
the next release on A before `init` processes the promotion, `init`
can request a reboot of the proven B outside the next granted turn.

## Evidence

- `main` in `init/main.go:202,289-305` identifies the trial before
  network setup. `interfacePasses.foreground` in `init/radios.go:189-204`
  can block in `waitForRadio` (`init/wireless.go:635-657`) when the
  only radio has a wrong key. Without a supplicant it waits forever.
  Only after network setup and the initial clock work does
  `clusterLife` start the watch (`init/main.go:349-357,493-495`).
- `provingWatch` in `init/proving.go:284-315` sets a deadline once.
  Each failed subscription returns before the timer check. At expiry
  it sends a reboot intent without rereading the store.
- `settleProvingWatch` in `init/proving.go:319-338` returns early for
  any staged record. It misses B's promotion and skips the change to
  the firmware preference when A is already staged.

A root switch error can also prevent fallback. This path comes from
inspection. `maybeSwitchRoot` in `init/switchroot.go:103-112` logs an
error and continues even if `switchRoot` has already deleted files
from the old root before a mount move fails (lines 175-225). If an
installed boot reaches `init/main.go:297-305` and cannot find k3s, it
takes the self-test path and powers off. An earlier storage or
identity failure can also call `failBoot` (lines 555-573).

The [guide to adding machines](../../docs/content/docs/guides/add-nodes.md#L54-L63)
and its [skill](../../skills/add-nodes/SKILL.md#L55-L64) say a machine
with only Wi-Fi reports a wrong passphrase in `kubectl get machines`.
The console can report it, but the operator cannot publish a fresh
condition until the machine joins. The [contributor guide](../../AGENTS.md#L21-L27)
also omits the local timeout when it describes who requests a reboot.

## The reproduction

At `b673d51a1`, save this block as `init/trial_test.go` under `liken/`.
From `liken/`, run the following command.

```sh
go test -race -count=1 -timeout=60s -run '^TestTrial(Radio|WatchFailure|Restaged)$' ./init
```

The first test uses the radio fixtures from `radios_test.go` and
`wireless_test.go`. It leaves the supplicant stream open without a
join, then closes it after checking the wait. The other tests check
reboot intents with a fake clock and fake firmware. `startTrialWatch`
in `provingwatch_test.go` starts B's trial with A proven. A single
wake after both writes makes the watch see the next staged release.

```go
package main

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/liken/machine"
)

func TestTrialRadio(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		heldConsole(t)
		r := refusedRadio("wlan0", "lab")
		r.radio.control = stubControl()
		s := scripted(map[string]*connection{"wlan0": r})
		done := make(chan struct{})
		go func() {
			s.passes(routesNowhere()).run([]machine.InterfaceSpec{declaredRadio("wlan0", "lab")}, labCluster())
			close(done)
		}()
		time.Sleep(provingTimeout + time.Minute)
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Error("foreground network setup still blocked after 11m")
		}
		close(r.radio.control.out)
		<-done
	})
}

func TestTrialWatchFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		old := watchReleaseStore
		watchReleaseStore = func(context.Context, string) (<-chan struct{}, error) {
			return nil, errors.New("watch unavailable")
		}
		t.Cleanup(func() { watchReleaseStore = old })
		root := t.TempDir()
		provenRelease(t, root, "0.1.0", "A")
		stagedRelease(t, root, "0.2.0", "B")
		p := newMachinePlane()
		reboots := make(chan machine.RebootIntent, 1)
		act := efiActuator{dir: slotFirmware(t, 0x0002, 0x0003)}
		trial := machine.SystemRelease{Version: "0.2.0", Slot: "B"}
		tree := machine.FactsTree{Dir: t.TempDir()}
		p.start("trial", provingWatch(act, trial, root, tree, reboots))
		time.Sleep(provingTimeout + 2*time.Minute)
		synctest.Wait()
		p.shutdown(time.Second)
		if len(reboots) == 0 {
			t.Error("no reset requested twelve minutes into an unproven trial")
		}
	})
}

func TestTrialRestaged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startTrialWatch(t, make(chan machine.RebootIntent, 1))
		synctest.Wait()
		if err := machine.SystemReleases(w.root).Promote(); err != nil {
			t.Fatal(err)
		}
		stagedRelease(t, w.root, "0.3.0", "A")
		w.watches.wake()
		synctest.Wait()
		time.Sleep(provingTimeout)
		synctest.Wait()
		if len(w.reboots) > 0 {
			t.Error("requested a timeout reboot after promotion")
		}
	})
}
```

The assertions failed with these messages.

```text
trial_test.go:29: foreground network setup still blocked after 11m
trial_test.go:56: no reset requested twelve minutes into an unproven trial
trial_test.go:74: requested a timeout reboot after promotion
```

The test is not in the tree, because a failing test cannot land on `main`.
The tests did not run a complete boot. To check the root switch path
in a disposable guest, boot a trial with a missing system image and
capture the serial console through the deadline. Check whether the
guest resets onto the proven slot, stops or powers off. Repeat with
a fault injected into the mount move after the old files are removed.
Neither drill has run.

## What a fix has to decide

When should the ten minutes start, and what can reset the machine
before k3s supervision starts? `init` could start a separate deadline
when it identifies the trial, with an explicit failure path for an
installed boot that cannot switch root. Another option is to record
the trial before the root switch so the deadline covers that work too.
Install, report and self-test boots need their own exit behavior.
[Milestone 98](../98-init-holds-the-hardware-watchdog.md) covers
hangs below userspace.

How should `init` tell whether this trial is pending, promoted or
withdrawn? It could compare both records with the original trial on
startup, wake, reconnect and expiry, or the operator could persist a
separate result for each trial. Either approach needs a deadline
independent of watch retries and a rule for an unreadable store.
