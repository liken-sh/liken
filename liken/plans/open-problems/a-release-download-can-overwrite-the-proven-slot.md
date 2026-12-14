# A release download can overwrite the proven slot

Open bugs, recorded on 2026-12-14. Unit tests reproduced the download
decision and the changes to the release store on 2026-12-14.

A machine can run slot B while slot A holds the last proven release.
Someone can select B in the firmware menu. A power cut after the
operator promotes A but before `init` changes the boot order can also
leave B first. When the cluster targets a third release, the operator
starts a download onto A, even while the machine waits for a reboot
turn. A manual reboot policy also leaves downloads enabled.

The operator can also withdraw a trial that it failed to promote, or
keep a trial that the cluster no longer wants. In the latter case an
unrelated reboot through `init` can try the old target if the slot and
firmware checks pass.

## Evidence

- `releaseToFetch` in `machine-operator/release.go:61-85` picks the
  slot opposite the running one. `convergeSystemRelease` starts the
  fetch at line 149 without checking the proven record.
  `fetchRelease` in `machine-operator/download.go:45-89` verifies the
  release document, removes the old one if different and replaces
  artifacts. `armProvingBoot` in `init/proving.go:148-159` checks for
  the proven slot only at reboot.
- `reconcile` in `machine-operator/reconcile.go:90,330-335` proceeds
  with release convergence after `settleSystemReleaseLifecycle`
  reports a failed promotion (`machine-operator/release.go:242-246`).
  If the running version matches the target, `versionConvergence`
  requests cleanup. `carryOutConvergence` in
  `machine-operator/staging.go:30-38` can then remove the record
  needed to retry the promotion.
- The [Cluster schema](../../cluster/manifests/clusters-crd.yaml)
  allows a catalog without a source. `NoReleaseSource` returns before
  `withdrawOtherStage`, and only a true condition requests cleanup
  (`machine-operator/release.go:49-59,125-143`).

## The reproduction

At `b673d51a1`, save this block as `machine-operator/slot_review_test.go`
under `liken/`. From `liken/`, run the following command.

```sh
go test -race -count=1 -timeout=60s -run '^TestRelease(Destination|Promotion|Retarget)$' ./machine-operator
```

`refusingFetcher` in `retarget_test.go` serves HTTP 404 in memory.
The first test checks the destination before any slot files change.
The next two tests run the release steps of one pass. A directory at
`proven.yaml` forces the promotion rename to fail while still allowing
withdrawal. Making the entire store read-only would hide the bug.
The last test switches from a staged release to another catalog entry
and omits the source. The version strings are local test fixtures.

```go
package main

import (
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/liken/machine"
)

func TestReleaseDestination(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		root := t.TempDir()
		store := machine.SystemReleases(root)
		settleSystemReleaseLifecycle(root, slotFacts("0.1.5", "A"), nil)
		facts := slotBackedFacts("0.1.0", "B")
		facts.Storage.MachineState.Backing = machine.BackingPartition
		settleSystemReleaseLifecycle(root, facts, nil)
		f, requests := refusingFetcher(t)
		convergeSystemRelease(store, clusterWithTarget("0.2.0"), autoMachine(), facts, f, turnAwaiting, nil)
		snap := awaitSettled(f)
		if requests.Load() != 0 {
			t.Errorf("fetch targets slot %s, request count %d, want zero", snap.fetch.slot, requests.Load())
		}
	})
}

func TestReleasePromotion(t *testing.T) {
	store, root := stagedStore(t, "0.2.0", "sha256:abcd")
	if err := os.Mkdir(filepath.Join(store.Dir(), "proven.yaml"), 0700); err != nil {
		t.Fatal(err)
	}
	out := &passOutcome{}
	facts := slotFacts("0.2.0", "B")
	settleSystemReleaseLifecycle(root, facts, out)
	if len(out.failures) != 1 {
		t.Fatal("expected a failed promotion")
	}
	c := convergeSystemRelease(store, clusterWithTarget("0.2.0"), autoMachine(), facts, nil, turnAwaiting, out)
	carryOutConvergence(c, store, t.TempDir(), "system release", time.Now(), out)
	if staged, err := store.LoadStaged(); err != nil || staged == nil {
		t.Errorf("%s lost the trial record after failed promotion, err=%v", c.condition.Reason, err)
	}
}

func TestReleaseRetarget(t *testing.T) {
	store, _ := stagedStore(t, "0.1.5", "sha256:abcd")
	target := clusterWithTarget("0.2.0")
	target.Spec.Releases.Source = ""
	facts := slotBackedFacts("0.1.0", "A")
	c := convergeSystemRelease(store, target, autoMachine(), facts, nil, turnAwaiting, nil)
	carryOutConvergence(c, store, t.TempDir(), "system release", time.Now(), nil)
	if staged, err := store.LoadStaged(); err != nil || staged != nil {
		t.Errorf("%s left the old target staged, err=%v", c.condition.Reason, err)
	}
}
```

The assertions failed with these messages.

```text
slot_review_test.go:25: fetch targets slot A, request count 1, want zero
slot_review_test.go:44: Converged lost the trial record after failed promotion, err=<nil>
slot_review_test.go:56: NoReleaseSource left the old target staged, err=<nil>
```

The test is not in the tree, because a failing test cannot land on `main`.
No test overwrote a slot or rebooted a machine.

## What a fix has to decide

When the running release differs from the proven one, should the
operator wait for a person to choose the proven slot or request a
turn to return to it? Either way, it could preserve both slots until
the running slot and version agree with a durable proven record, and
stop release cleanup and downloads for the pass if promotion fails.

Should changing the target withdraw a different staged release even
without a source? The operator could compare the staged identity with
the catalog before deciding whether it can fetch, or record an
explicit cancellation that `init` checks before arming a trial.
