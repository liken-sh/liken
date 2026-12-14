package main

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/liken/machine"
)

// The foreground boot can block before anything reads reboot intents.
// Serialize the handoff with a reset so k3s cannot start during one.
type trialRecovery struct {
	root        string
	slot        string
	mu          sync.Mutex
	requested   bool
	networkHash string
	reset       func(string)
	reboots     chan<- machine.RebootIntent
}

func startTrialRecovery(p *machinePlane, act bootActuator, trial *machine.SystemRelease, root string, tree machine.FactsTree, reset func(string)) *trialRecovery {
	r := &trialRecovery{root: root, reset: reset}
	if trial != nil {
		r.slot = trial.Slot
		p.start("the proving watch", provingWatch(act, *trial, root, tree, r))
	}
	return r
}

func (r *trialRecovery) supervise(reboots chan<- machine.RebootIntent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reboots = reboots
}

func (r *trialRecovery) timeout(ctx context.Context, reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.timeoutLocked(ctx, reason)
}

func (r *trialRecovery) timeoutLocked(ctx context.Context, reason string) {
	// A network edit and an OS release may be on trial together.
	if r.requested || ctx.Err() != nil {
		return
	}
	r.requested = true
	if r.reboots == nil {
		r.reset(reason)
		return
	}
	select {
	case r.reboots <- machine.RebootIntent{Reason: reason}:
	case <-ctx.Done():
	}
}

func (r *trialRecovery) networkTrial(hash string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.networkHash = hash
}

func (r *trialRecovery) fail(err error) {
	if !r.recoverFailure(err) {
		failBoot(err)
	}
}

// Only a failed trial has a different configuration or slot to try.
// Leave the machine off when it would repeat this failure at every boot.
func (r *trialRecovery) recoverFailure(cause error) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.requested {
		return true
	}
	r.requested = true
	var retry bool
	if r.networkHash != "" {
		rejected, err := machine.MachineManifests(r.root).ResolveNetworkTrial(r.networkHash, cause.Error())
		if err != nil {
			fmt.Fprintf(os.Stderr, "liken: rejecting the failed network edit: %v\n", err)
		}
		retry = rejected
	}
	if r.slot != "" {
		attempted, err := attemptedTrial(r.root, r.slot)
		if err != nil {
			fmt.Fprintf(os.Stderr, "liken: system: checking whether slot %s is a trial: %v\n", r.slot, err)
		}
		retry = retry || attempted
	}
	if retry {
		recordFailStop(r.root, cause.Error(), time.Now().UTC())
		r.reset(cause.Error())
	}
	return retry
}

// No k3s child exists yet. The firmware has consumed the one-shot.
// Avoid the normal reboot path, which waits for setup and can arm another trial.
func resetTrial(reason string) {
	fmt.Fprintf(os.Stderr, "liken: system: %s, so init reboots before starting k3s\n", reason)
	quiesceDisks()
	unix.Sync()
	if err := unix.Reboot(unix.LINUX_REBOOT_CMD_RESTART); err != nil {
		fmt.Fprintf(os.Stderr, "liken: resetting the trial: %v\n", err)
	}
	for {
		time.Sleep(time.Hour)
	}
}

// Before storage settlement a slot number alone cannot distinguish a
// trial from a broken default. Resetting the latter would loop.
func recoverEarlyTrial(cause error) {
	slot := bootParamValue("liken.slot")
	if slot == "" {
		return
	}
	ok, err := earlyTrial(slot)
	if err != nil {
		fmt.Fprintf(os.Stderr, "liken: system: checking whether slot %s is a trial: %v\n", slot, err)
		return
	}
	if ok {
		resetTrial(cause.Error())
	}
}

func earlyTrial(slot string) (bool, error) {
	part, err := findMachineStatePartition()
	if err != nil || part == nil {
		return false, err
	}
	dev := devRoot + "/" + part.name
	if err := checkRoleFilesystem(machine.MachineStateRole, dev); err != nil {
		return false, err
	}
	if err := os.MkdirAll(manifestPeekPoint, 0o755); err != nil {
		return false, err
	}
	if err := mountFilesystem(dev, manifestPeekPoint, "ext4", unix.MS_RDONLY, ""); err != nil {
		return false, err
	}
	defer unmountFilesystem(manifestPeekPoint, 0)
	return attemptedTrial(manifestPeekPoint, slot)
}

func attemptedTrial(root, slot string) (bool, error) {
	store := machine.SystemReleases(root)
	raw, err := store.LoadStaged()
	if err != nil || raw == nil {
		return false, err
	}
	trial, err := machine.ParseSystemRelease(raw)
	if err != nil || trial.Slot != slot {
		return false, err
	}
	attempted, err := store.LoadAttempted()
	if err != nil || attempted != machine.ManifestHash(raw) {
		return false, err
	}
	proven, err := readProvenRecord(root)
	return proven != nil && proven.Slot != slot, err
}
