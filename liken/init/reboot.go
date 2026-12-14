package main

// Only PID 1 can shut a machine down correctly, so the machine
// operator never reboots the machine itself. It writes an intent file
// (machine/reboot.go defines them) and init acts on it.
//
// Init opens an inotify watch on the intent directory first, then
// scans the directory once, then scans again on every event. Because
// the watch opens before the first scan, an intent written during the
// scan still produces an event. A scan reads the directory as it is
// and ignores what the event reported. The operator writes each
// intent with writeAtomic, which renames a finished file into the
// directory, so every write produces IN_MOVED_TO.
//
// The machine raises the per-user inotify limits at boot (osSysctls in
// system.go), so a watch that fails to start is a fault. The machine
// plane reports it on the console and retries with backoff. There is
// no polling fallback, because it would hide the fault.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/liken/machine"
)

// watchIntentDir is a variable so a test can substitute a watch that
// stops.
var watchIntentDir = machine.WatchDir

// The intent watch and the supervisor live across different failures.
// Keep one reply channel per request. If the watch stops during a
// restart, the supervisor can still reply, and the next watch picks up
// that reply without asking for another restart.
type restartRequest struct {
	machine.RestartIntent
	result chan error
}

type intentDelivery struct {
	tree     machine.FactsTree
	result   <-chan error
	removing bool
	retry    <-chan time.Time
	delay    time.Duration
	load     *machine.ModulesIntent
}

func watchForOperatorIntents(ctx context.Context, dir string, record *intentDelivery,
	reboots chan<- machine.RebootIntent, restarts chan<- restartRequest,
	loads chan<- machine.ModulesIntent) error {
	wake, err := watchIntentDir(ctx, dir)
	if err != nil {
		return fmt.Errorf("watching %s: %w", dir, err)
	}
	for {
		reboot, err := machine.ReadRebootIntent(dir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "liken: reading the reboot intent: %v\n", err)
			reboot = &machine.RebootIntent{Reason: "an unreadable reboot intent"}
		}
		if reboot != nil {
			select {
			case reboots <- *reboot:
			case <-ctx.Done():
			}
			return nil
		}

		// While a driver blocks in the kernel the load queue can fill.
		// Leave the next request in the directory until this one goes
		// through, and keep accepting reboots and cancellation.
		if record.load == nil {
			record.load, err = machine.TakeModulesIntent(dir)
			if err != nil {
				fmt.Fprintf(os.Stderr, "liken: reading the modules intent: %v\n", err)
			}
		}
		var sendLoad chan<- machine.ModulesIntent
		var load machine.ModulesIntent
		if record.load != nil {
			sendLoad, load = loads, *record.load
		}
		var sendRestart chan<- restartRequest
		var request restartRequest
		if intent := record.takeRestart(dir); intent != nil {
			sendRestart = restarts
			request = restartRequest{RestartIntent: *intent, result: make(chan error, 1)}
		}

		select {
		case <-ctx.Done():
			return nil
		case _, ok := <-wake:
			if !ok {
				return fmt.Errorf("the inotify watch on %s ended", dir)
			}
		case sendLoad <- load:
			record.load = nil
		case sendRestart <- request:
			record.result = request.result
		case err := <-record.result:
			record.result = nil
			if err != nil {
				record.retryRestart(err)
			} else {
				record.removing = true
			}
		case <-record.retry:
			record.retry = nil
		}
	}
}

func (r *intentDelivery) retryRestart(err error) {
	r.delay = min(30*time.Second, max(time.Second, 2*r.delay))
	fmt.Fprintf(os.Stderr, "liken: retrying the restart request in %s: %v\n", r.delay, err)
	r.retry = time.After(r.delay)
}

// A failed removal leaves a completed request in the directory.
// Only retry the removal, even if the watch itself has restarted.
func (r *intentDelivery) takeRestart(dir string) *machine.RestartIntent {
	if r.result != nil || r.retry != nil {
		return nil
	}
	if r.removing {
		if err := machine.ClearRestartInProgress(dir); err != nil {
			r.tree.WriteRestartIntentNotDeleted(err.Error())
			r.retryRestart(err)
			return nil
		}
		r.tree.WriteRestartIntentNotDeleted("")
		r.removing, r.delay = false, 0
	}
	err := machine.TakeRestartIntent(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, fs.ErrExist) {
		r.retryRestart(err)
		return nil
	}
	// The watch may have stopped after the rename, before delivery.
	// A repeated intent from an older operator stays at the pending name.
	restart, err := machine.ReadRestartInProgress(dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "liken: reading the restart intent: %v\n", err)
		return &machine.RestartIntent{Reason: "an unreadable restart intent"}
	}
	return restart
}

// rebootMachine stops the machine in the reverse of the order it
// started and restarts it. It never returns, because PID 1 must not
// exit. When the reboot syscall fails, the machine stays up for a
// person to investigate. Under QEMU's -no-reboot flag the restart
// makes QEMU exit, so a test with a time limit can wait for that.
func rebootMachine(intent machine.RebootIntent) {
	fmt.Printf("liken: rebooting: %s\n", intent.Reason)
	// The flag is never cleared. It stops the proving watch, which can
	// still run, from undoing the trial boot that is armed below.
	shuttingDown.Store(true)
	// Each supplicant runs under a loop that restarts it, so the
	// SIGTERM in killEverything would only make the loop start it again.
	// Stopping it through its loop lets it deauthenticate once.
	stopSupplicants()
	killEverything()
	// The boot slot and the firmware's boot entries are checked and
	// corrected here, because something can damage them while the
	// machine runs (some cloud hosts rewrite the MBR of a running
	// guest), and then the machine would not boot again. This runs
	// after killEverything, so no process, such as the machine operator
	// downloading a release, can write a slot after the check. See
	// assertAndArmForReboot in proving.go.
	assertAndArmForReboot(chooseBootActuator(), machine.MachineStateDir,
		bootParamValue("liken.slot"), intent.KeepBootNext)
	// The machine plane runs the reaper, so it stops only after
	// killEverything has ended every other process.
	plane.shutdown(10 * time.Second)
	// Remounting read-only records a clean shutdown on filesystems that
	// are still busy at unmount. quiesce.go explains.
	quiesceDisks()
	unmountRoleMounts(unix.MNT_DETACH, false)
	syncLogs()
	unix.Sync()
	if err := unix.Reboot(unix.LINUX_REBOOT_CMD_RESTART); err != nil {
		fmt.Fprintf(os.Stderr, "liken: the reboot system call returned an error, so the machine stays up: %v\n", err)
	}
	for {
		time.Sleep(time.Hour)
	}
}
