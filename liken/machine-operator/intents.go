package main

import (
	"context"
	"fmt"

	"github.com/liken-sh/liken/liken/machine"
)

type hostRequest struct {
	message     string
	restart     *machine.RestartIntent
	load        *machine.ModuleLoad
	queued      *machine.ModulesIntent
	recoverable bool
}

// Init renames a pending restart before reading the stores. Reading
// the names in reverse order could miss it on both sides of the rename.
// An absent protocol fact cannot disprove a reservation on disk.
func hostBusy() (hostRequest, error) {
	var busy hostRequest
	reboot, err := machine.ReadRebootIntent(operatorRunDir)
	if err != nil {
		return busy, err
	}
	if reboot != nil {
		busy.message = "Init has a reboot request for this boot"
		return busy, nil
	}
	pending, err := machine.ReadRestartIntent(operatorRunDir)
	if err != nil {
		return busy, err
	}
	if pending != nil {
		busy.message = "Init has a k3s restart request"
		return busy, nil
	}
	busy.restart, err = machine.ReadRestartInProgress(operatorRunDir)
	if err != nil {
		return busy, err
	}
	state, err := factsTree.ReadK3sRestart()
	if err != nil {
		return busy, err
	}
	if state.State == machine.K3sRestartWaiting || state.State == machine.K3sRestartDidNotStop {
		busy.message = "Init is waiting for k3s"
		busy.recoverable = true
	} else if busy.restart != nil {
		// A render can fail before the supervisor starts waiting for
		// k3s. The in-progress file still reserves the original inputs.
		busy.message = "Init is applying a k3s restart"
		busy.recoverable = true
	}
	load, err := machine.ReadModulesIntent(operatorRunDir)
	if err != nil {
		return busy, err
	}
	if load != nil && busy.message == "" {
		busy.queued = load
		busy.message = fmt.Sprintf("Init has a live load request for spec %.12s", load.ManifestHash)
	}
	return busy, nil
}

// A live load may have left the intent directory and still be in the
// kernel. The current stage can already be newer than the load
// that is updating the shared module and parameter files.
func (b *hostRequest) checkLoad(boot machine.BootStatus) error {
	load, err := factsTree.ReadModuleLoad()
	if err != nil {
		return err
	}
	b.load = load
	if (b.message != "" && b.queued == nil) || load == nil || !load.Pending(boot, load.RequestedHash) {
		return nil
	}
	b.message = fmt.Sprintf("Init is recording the result of loading spec %.12s (%s)", load.RequestedHash, load.Outcome)
	b.recoverable = true
	return nil
}

func watchRestart(ctx context.Context) (<-chan struct{}, error) {
	return machine.WatchName(ctx, operatorRunDir, machine.RestartInProgressFile)
}
