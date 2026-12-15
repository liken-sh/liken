package main

// converge.go makes each convergence decision in a pure function, so a
// test can check it without files. This file carries out a decision: it
// writes the staged document, the rejection record, and the intent files
// that init reads.

import (
	"errors"
	"fmt"
	"time"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/machine"
)

// A document carries the stage observed during the comparison. A
// second writer can replace it before this pass withdraws the edit.
type document struct {
	convergence
	store     machine.ManifestStore
	what      string
	before    string
	rejection *machine.Rejection
	err       error
}

func readDocument(store machine.ManifestStore, what, condition string, err error) document {
	d := document{store: store, what: what, err: err}
	d.condition.Type = condition
	if d.err == nil {
		d.before, d.err = stagedHash(store)
	}
	if d.err == nil {
		d.rejection, d.err = store.LoadRejection()
	}
	if d.err != nil {
		d.condition = stageFailure(condition, what, d.err)
	}
	return d
}

func stagedHash(store machine.ManifestStore) (string, error) {
	raw, err := store.LoadStaged()
	if raw == nil || err != nil {
		return "", err
	}
	return machine.ManifestHash(raw), nil
}

func stageFailure(condition, what string, err error) api.Condition {
	return notConverged(condition, "StagingFailed", fmt.Sprintf("Cannot prepare the %s: %v", what, err))
}

func (d document) checkStage(want string) error {
	got, err := stagedHash(d.store)
	if err != nil {
		return err
	}
	if got != want {
		return fmt.Errorf("the staged %s changed (got %.12q, expected %.12q)", d.what, got, want)
	}
	return nil
}

func (d *document) prepare(out *passOutcome) {
	if d.err == nil && (d.withdraw || d.stage) {
		d.err = d.checkStage(d.before)
	}
	if d.err == nil {
		d.err = stageDocument(d.convergence, d.store, d.what, out)
	}
	if d.err != nil {
		d.condition = stageFailure(d.condition.Type, d.what, d.err)
		out.fail("preparing the "+d.what, d.err)
	}
}

func stageDocument(conv convergence, store machine.ManifestStore, what string, out *passOutcome) error {
	var err error
	if conv.withdraw {
		err = store.WithdrawStaged()
		if err == nil {
			out.wrote("withdrawing the staged " + what)
		}
	}
	if conv.clearRejection {
		// A crash during rejection can leave the attempt in place.
		// Clear only this exact retry before removing its rejection,
		// or init will skip it on restart and reject it on reboot.
		if conv.stage && conv.condition.Type == "ClusterConverged" {
			attempt, readErr := store.LoadAttempted()
			if readErr != nil {
				return readErr
			}
			if attempt == conv.hash {
				if clearErr := store.WriteAttempted(""); clearErr != nil {
					return clearErr
				}
			}
		}
		if clearErr := store.ClearRejection(); clearErr != nil {
			err = errors.Join(err, clearErr)
		} else {
			out.wrote("clearing the " + what + " rejection record")
		}
	}
	if err == nil && conv.stage {
		if err = store.WriteStaged(conv.manifest); err == nil {
			out.wrote("staging the " + what)
			fmt.Printf("staged %s %.12s for the next boot\n", what, conv.hash)
		}
	}
	return err
}

func publishIntent(conv convergence, runDir, what string, now time.Time, out *passOutcome) api.Condition {
	step := "writing the intent for the " + what
	failed := func(err error) api.Condition {
		out.fail(step, err)
		return stageFailure(conv.condition.Type, what, err)
	}
	switch {
	case conv.requestReboot:
		reason := "applying the staged " + what
		if conv.returnsToProven() {
			reason = conv.pending.Summary
		}
		intent := &machine.RebootIntent{
			Reason:       reason,
			ManifestHash: conv.hash,
			KeepBootNext: conv.keepBootNext,
			RequestedAt:  now,
		}
		if err := machine.WriteRebootIntent(runDir, intent); err != nil {
			return failed(err)
		}
		out.wrote(step)
		fmt.Printf("requested a reboot (%s, %.12s)\n", reason, conv.hash)
	case conv.requestRestart:
		intent := &machine.RestartIntent{
			Reason:      "applying the staged " + what,
			RequestedAt: now,
		}
		if err := machine.WriteRestartIntent(runDir, intent); err != nil {
			return failed(err)
		}
		out.wrote(step)
		fmt.Printf("requested a k3s restart to apply %s %.12s\n", what, conv.hash)
	case conv.requestLoad:
		intent := &machine.ModulesIntent{
			Reason:       "loading the staged " + what + "'s added modules",
			ManifestHash: conv.hash,
			RequestedAt:  now,
		}
		if err := machine.WriteModulesIntent(runDir, intent); err != nil {
			return failed(err)
		}
		out.wrote(step)
		fmt.Printf("requested a live module load to apply %s %.12s\n", what, conv.hash)
	}
	return conv.condition
}
