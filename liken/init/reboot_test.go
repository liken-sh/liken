package main

// The shutdown sequence in rebootMachine runs only as PID 1, so these
// tests cover only the intent watch, and the QEMU harness tests the
// shutdown.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/liken/machine"
)

// intentRecord returns an empty record of the restart intents acted
// on, whose facts go to a temporary tree.
func intentRecord(t *testing.T) *restartIntentRecord {
	t.Helper()
	return &restartIntentRecord{tree: machine.FactsTree{Dir: t.TempDir()}}
}

// watchIntents starts the watch on a temporary directory and returns
// the directory and the channels the watch sends on.
func watchIntents(t *testing.T) (string, chan machine.RebootIntent, chan machine.RestartIntent, chan machine.ModulesIntent) {
	t.Helper()
	dir := t.TempDir()
	reboots := make(chan machine.RebootIntent, 1)
	restarts := make(chan machine.RestartIntent, 1)
	loads := make(chan machine.ModulesIntent, 1)
	// The scan reads modules last. Receiving this intent proves that
	// the watch is open and the initial scan reached its end.
	if err := machine.WriteModulesIntent(dir, &machine.ModulesIntent{Reason: "initial scan"}); err != nil {
		t.Fatalf("writing the initial modules intent: %v", err)
	}
	record := intentRecord(t)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- watchForOperatorIntents(ctx, dir, record, reboots, restarts, loads)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("watching for intents: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Error("the intent watch did not stop after cancellation")
		}
	})
	select {
	case got := <-loads:
		if got.Reason != "initial scan" {
			t.Fatalf("the first modules intent was %+v, want the initial scan", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the initial scan did not send the modules intent")
	}
	return dir, reboots, restarts, loads
}

func TestWatchReturnsAnErrorWhenTheDirectoryIsMissing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "does-not-exist")
	reboots := make(chan machine.RebootIntent, 1)
	restarts := make(chan machine.RestartIntent, 1)
	loads := make(chan machine.ModulesIntent, 1)

	done := make(chan error, 1)
	go func() {
		done <- watchForOperatorIntents(t.Context(), dir, intentRecord(t), reboots, restarts, loads)
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("watching a missing directory returned nil, want an error")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("watching a missing directory did not return within 2 seconds, want it to return")
	}
}

func TestWatchDeliversARebootIntent(t *testing.T) {
	dir, reboots, _, _ := watchIntents(t)

	select {
	case got := <-reboots:
		t.Fatalf("received %+v during the initial scan, want none", got)
	default:
	}

	want := machine.RebootIntent{Reason: "applying the staged spec", ManifestHash: "abc"}
	if err := machine.WriteRebootIntent(dir, &want); err != nil {
		t.Fatalf("writing the reboot intent: %v", err)
	}
	select {
	case got := <-reboots:
		if got.Reason != want.Reason || got.ManifestHash != want.ManifestHash {
			t.Errorf("the intent is %+v, want %+v", got, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no reboot intent arrived within 2 seconds of writing it, want one")
	}
}

func TestWatchDeliversAnIntentOnTheEventPath(t *testing.T) {
	// An intent written after the first scan can arrive only through
	// an inotify event, because the watch has no timer.
	dir, _, restarts, _ := watchIntents(t)

	select {
	case got := <-restarts:
		t.Fatalf("received %+v during the initial scan, want none", got)
	default:
	}

	// Each intent of the operator has the time of its pass, which tells
	// init that it is a new request.
	want := machine.RestartIntent{Reason: "applying the staged cluster document", RequestedAt: time.Now()}
	if err := machine.WriteRestartIntent(dir, &want); err != nil {
		t.Fatalf("writing the restart intent: %v", err)
	}
	select {
	case got := <-restarts:
		if got.Reason != want.Reason {
			t.Errorf("the intent is %+v, want %+v", got, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no restart intent arrived within 2 seconds of writing it after the first scan, want one")
	}
}

func TestWatchHonorsAnUnreadableRebootIntent(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "reboot-intent.yaml"), []byte("{garbled"), 0o644); err != nil {
		t.Fatalf("writing the unreadable reboot intent file: %v", err)
	}
	reboots := make(chan machine.RebootIntent, 1)
	restarts := make(chan machine.RestartIntent, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := watchForOperatorIntents(ctx, dir, intentRecord(t), reboots, restarts, make(chan machine.ModulesIntent, 1)); err != nil {
		t.Fatalf("watching the intent directory: %v", err)
	}
	intent := <-reboots
	if intent.Reason == "" {
		t.Error("the reason of the reboot intent is empty, want a placeholder reason for the console")
	}
}

func TestWatchConsumesARestartIntentAndKeepsWatching(t *testing.T) {
	dir, _, restarts, _ := watchIntents(t)

	// Each intent of the operator has the time of its pass, which tells
	// init that it is a new request.
	want := machine.RestartIntent{Reason: "applying the staged cluster document", RequestedAt: time.Now()}
	if err := machine.WriteRestartIntent(dir, &want); err != nil {
		t.Fatalf("writing the restart intent: %v", err)
	}
	select {
	case got := <-restarts:
		if got.Reason != want.Reason {
			t.Errorf("the intent is %+v, want %+v", got, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no restart intent arrived within 2 seconds of writing it, want one")
	}

	if intent, err := machine.ReadRestartIntent(dir); err != nil || intent != nil {
		t.Errorf("reading the restart intent after delivery returned %+v and %v, want the file deleted", intent, err)
	}

	if err := machine.WriteRestartIntent(dir, &machine.RestartIntent{Reason: "another change", RequestedAt: time.Now().Add(time.Second)}); err != nil {
		t.Fatalf("writing the second restart intent: %v", err)
	}
	select {
	case got := <-restarts:
		if got.Reason != "another change" {
			t.Errorf("the intent is %+v, want reason \"another change\"", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no second restart intent arrived, want the watch to continue after the first")
	}
}

func TestWatchConsumesAModulesIntentAndKeepsWatching(t *testing.T) {
	dir, _, _, loads := watchIntents(t)

	want := machine.ModulesIntent{Reason: "loading the staged spec's added modules", ManifestHash: "abc"}
	if err := machine.WriteModulesIntent(dir, &want); err != nil {
		t.Fatalf("writing the modules intent: %v", err)
	}
	select {
	case got := <-loads:
		if got.Reason != want.Reason || got.ManifestHash != want.ManifestHash {
			t.Errorf("the intent is %+v, want %+v", got, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no modules intent arrived within 2 seconds of writing it, want one")
	}

	if intent, err := machine.ReadModulesIntent(dir); err != nil || intent != nil {
		t.Errorf("reading the modules intent after delivery returned %+v and %v, want the file deleted", intent, err)
	}

	if err := machine.WriteModulesIntent(dir, &machine.ModulesIntent{Reason: "another edit"}); err != nil {
		t.Fatalf("writing the second modules intent: %v", err)
	}
	select {
	case got := <-loads:
		if got.Reason != "another edit" {
			t.Errorf("the intent is %+v, want reason \"another edit\"", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no second modules intent arrived, want the watch to continue after the first")
	}
}

func TestWatchPrefersARebootWhenBothIntentsExist(t *testing.T) {
	dir := t.TempDir()
	if err := machine.WriteRestartIntent(dir, &machine.RestartIntent{Reason: "restart"}); err != nil {
		t.Fatalf("writing the restart intent: %v", err)
	}
	if err := machine.WriteRebootIntent(dir, &machine.RebootIntent{Reason: "reboot"}); err != nil {
		t.Fatalf("writing the reboot intent: %v", err)
	}
	reboots := make(chan machine.RebootIntent, 1)
	restarts := make(chan machine.RestartIntent, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := watchForOperatorIntents(ctx, dir, intentRecord(t), reboots, restarts, make(chan machine.ModulesIntent, 1)); err != nil {
		t.Fatalf("watching the intent directory: %v", err)
	}
	select {
	case got := <-reboots:
		if got.Reason != "reboot" {
			t.Errorf("the reboot intent is %+v, want reason \"reboot\"", got)
		}
	default:
		t.Fatal("no reboot intent was sent, want one")
	}
	select {
	case got := <-restarts:
		t.Errorf("a restart intent %+v was sent, want only the reboot", got)
	default:
	}
}

func TestWatchHonorsAnUnreadableRestartIntent(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "restart-intent.yaml"), []byte("{not yaml"), 0o644); err != nil {
		t.Fatalf("writing the unreadable restart intent file: %v", err)
	}
	reboots := make(chan machine.RebootIntent, 1)
	restarts := make(chan machine.RestartIntent, 1)
	ctx, cancel := context.WithCancel(t.Context())

	done := make(chan error, 1)
	go func() {
		done <- watchForOperatorIntents(ctx, dir, intentRecord(t), reboots, restarts, make(chan machine.ModulesIntent, 1))
	}()
	intent := <-restarts
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("watching the intent directory: %v", err)
	}
	if intent.Reason != "an unreadable restart intent" {
		t.Errorf("the restart reason is %q, want \"an unreadable restart intent\"", intent.Reason)
	}
}

// Returning nil would tell the machine plane not to start the watch
// again.
func TestTheIntentWatchEndsWithAnErrorWhenItsWatchStops(t *testing.T) {
	saved := watchIntentDir
	t.Cleanup(func() { watchIntentDir = saved })
	watchIntentDir = func(context.Context, string) (<-chan struct{}, error) {
		stopped := make(chan struct{})
		close(stopped)
		return stopped, nil
	}

	err := watchForOperatorIntents(t.Context(), t.TempDir(), intentRecord(t),
		make(chan machine.RebootIntent, 1), make(chan machine.RestartIntent, 1), make(chan machine.ModulesIntent, 1))

	if err == nil {
		t.Error("the intent watch returned nil after its watch ended, want an error so the machine plane starts it again")
	}
}

// unremovableIntent puts a non-empty directory where an intent file
// belongs. Reading it fails, and removing it fails even for root.
func unremovableIntent(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, name, "stuck"), 0o755); err != nil {
		t.Fatalf("creating the undeletable intent directory: %v", err)
	}
}

func TestScanIntentsDeliversIntentsItCannotConsume(t *testing.T) {
	dir := t.TempDir()
	unremovableIntent(t, dir, "restart-intent.yaml")
	unremovableIntent(t, dir, "modules-intent.yaml")
	restarts := make(chan machine.RestartIntent, 1)
	loads := make(chan machine.ModulesIntent, 1)

	ended := scanIntents(dir, intentRecord(t), make(chan machine.RebootIntent, 1), restarts, loads)

	if ended || len(restarts) != 1 || len(loads) != 1 {
		t.Fatalf("the scan returned %v with %d restarts and %d loads, want false with one of each", ended, len(restarts), len(loads))
	}
	if restart, load := <-restarts, <-loads; restart.Reason != "an unreadable restart intent" || load.Reason != "an unreadable modules intent" {
		t.Errorf("the reasons are %q and %q, want the placeholders for unreadable restart and modules intents", restart.Reason, load.Reason)
	}
}

func TestTwoScansOfAnUndeletableRestartIntentSendOneRestart(t *testing.T) {
	dir := t.TempDir()
	unremovableIntent(t, dir, "restart-intent.yaml")
	record := intentRecord(t)
	restarts := make(chan machine.RestartIntent, 2)

	scanIntents(dir, record, make(chan machine.RebootIntent, 1), restarts, make(chan machine.ModulesIntent, 2))
	scanIntents(dir, record, make(chan machine.RebootIntent, 1), restarts, make(chan machine.ModulesIntent, 2))

	if len(restarts) > 1 {
		t.Errorf("two scans of one restart intent that cannot be deleted sent %d restarts, want at most 1", len(restarts))
	}
	deleteError, err := record.tree.ReadRestartIntentNotDeleted()
	if err != nil {
		t.Fatalf("reading the delete error: %v", err)
	}
	if !strings.Contains(deleteError, "restart-intent.yaml") {
		t.Errorf("the reported delete error is %q, want the error of the failed delete, for IntentNotDeleted", deleteError)
	}
}

func TestADeleteThatSucceedsClearsTheReportedError(t *testing.T) {
	dir := t.TempDir()
	unremovableIntent(t, dir, "restart-intent.yaml")
	record := intentRecord(t)
	restarts := make(chan machine.RestartIntent, 2)
	scanIntents(dir, record, make(chan machine.RebootIntent, 1), restarts, make(chan machine.ModulesIntent, 2))

	if err := os.RemoveAll(filepath.Join(dir, "restart-intent.yaml")); err != nil {
		t.Fatalf("removing the undeletable intent: %v", err)
	}
	if err := machine.WriteRestartIntent(dir, &machine.RestartIntent{Reason: "next pass", RequestedAt: time.Now()}); err != nil {
		t.Fatalf("writing the next restart intent: %v", err)
	}
	scanIntents(dir, record, make(chan machine.RebootIntent, 1), restarts, make(chan machine.ModulesIntent, 2))

	if len(restarts) != 2 {
		t.Errorf("the scans sent %d restarts, want 2, because the second intent has a new RequestedAt", len(restarts))
	}
	if deleteError, _ := record.tree.ReadRestartIntentNotDeleted(); deleteError != "" {
		t.Errorf("the reported delete error is %q after a delete succeeded, want none", deleteError)
	}
}

func TestEachUnreadableRestartIntentThatIsDeletedSendsARestart(t *testing.T) {
	dir := t.TempDir()
	record := intentRecord(t)
	restarts := make(chan machine.RestartIntent, 2)

	for range 2 {
		if err := os.WriteFile(filepath.Join(dir, "restart-intent.yaml"), []byte("reason: [unclosed"), 0o644); err != nil {
			t.Fatalf("writing an unreadable restart intent: %v", err)
		}
		scanIntents(dir, record, make(chan machine.RebootIntent, 1), restarts, make(chan machine.ModulesIntent, 2))
	}

	if len(restarts) != 2 {
		t.Errorf("two unreadable restart intents, each deleted, sent %d restarts, want 2, because each file is a new request", len(restarts))
	}
}
