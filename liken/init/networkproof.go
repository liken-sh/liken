package main

import (
	"context"
	"fmt"
	"time"

	"github.com/liken-sh/liken/liken/machine"
)

// The operator promotes only the manifest it sees on this boot. The
// deadline starts before the first interface wait. A retry after a
// store error must never give a bad edit another ten minutes.
func networkDeadline(store machine.ManifestStore, hash string, recovery *trialRecovery) func(context.Context) error {
	deadline := time.Now().Add(provingTimeout)
	return func(ctx context.Context) error {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(time.Until(deadline)):
		}
		reason := fmt.Sprintf("the machine did not rejoin the API within %s after the network edit", provingTimeout)
		// Hold the lock until the reset is requested. Otherwise a setup
		// failure after rejection can see no pending edit and power off.
		recovery.mu.Lock()
		defer recovery.mu.Unlock()
		if recovery.requested || ctx.Err() != nil {
			return nil
		}
		rejected, err := store.ResolveNetworkTrial(hash, reason)
		// The rejection was already durable when the trial started.
		// Failure to sync marker cleanup cannot undo that decision.
		if rejected {
			recovery.timeoutLocked(ctx, reason)
		}
		if err != nil {
			return fmt.Errorf("checking network trial %.12s: %w", hash, err)
		}
		return nil
	}
}
