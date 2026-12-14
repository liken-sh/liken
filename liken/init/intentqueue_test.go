package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/liken/machine"
)

func intentEvents(t *testing.T) chan struct{} {
	t.Helper()
	events := make(chan struct{}, 1)
	saved := watchIntentDir
	t.Cleanup(func() { watchIntentDir = saved })
	watchIntentDir = func(context.Context, string) (<-chan struct{}, error) { return events, nil }
	return events
}

type intentQueue struct {
	dir     string
	events  chan struct{}
	reboots chan machine.RebootIntent
	loads   chan machine.ModulesIntent
	done    chan error
	cancel  context.CancelFunc
}

func fullModuleQueue(t *testing.T) *intentQueue {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	q := &intentQueue{
		dir: t.TempDir(), events: intentEvents(t), cancel: cancel,
		reboots: make(chan machine.RebootIntent, 1), loads: make(chan machine.ModulesIntent, 1),
		done: make(chan error, 1),
	}
	q.loads <- machine.ModulesIntent{ManifestHash: "first"}
	if err := machine.WriteModulesIntent(q.dir, &machine.ModulesIntent{ManifestHash: "second"}); err != nil {
		t.Fatal(err)
	}
	record := intentRecord(t)
	go func() {
		q.done <- watchForOperatorIntents(ctx, q.dir, record, q.reboots, make(chan restartRequest, 1), q.loads)
		close(q.done)
	}()
	t.Cleanup(func() {
		cancel()
		synctest.Wait()
		select {
		case <-q.loads:
		default:
		}
		<-q.done
	})
	synctest.Wait()
	return q
}

func TestAFullModuleQueueAllowsAReboot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := fullModuleQueue(t)
		if err := machine.WriteRebootIntent(q.dir, &machine.RebootIntent{Reason: "reboot"}); err != nil {
			t.Fatal(err)
		}
		q.events <- struct{}{}
		synctest.Wait()
		if len(q.reboots) != 1 {
			t.Error("no reboot arrived while the module queue was full")
		}
	})
}

func TestAFullModuleQueueAllowsCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := fullModuleQueue(t)
		q.cancel()
		synctest.Wait()
		select {
		case err := <-q.done:
			if err != nil {
				t.Fatal(err)
			}
		default:
			t.Error("the intent watch did not stop on cancellation")
		}
	})
}

func TestAFullModuleQueueDeliversTheNextLoadWhenTheLoaderResumes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := fullModuleQueue(t)
		<-q.loads
		synctest.Wait()
		if len(q.loads) != 1 || (<-q.loads).ManifestHash != "second" {
			t.Error("the second load did not arrive after the first one completed")
		}
	})
}

func (w *supervisorWorld) watchRestart(t *testing.T, reason string) string {
	t.Helper()
	dir := t.TempDir()
	if err := machine.WriteRestartIntent(dir, &machine.RestartIntent{Reason: reason}); err != nil {
		t.Fatal(err)
	}
	record := intentRecord(t)
	intentEvents(t)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- watchForOperatorIntents(ctx, dir, record, w.reboots, w.restarts, make(chan machine.ModulesIntent, 1))
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	synctest.Wait()
	return dir
}

func TestTheRestartFileSurvivesUntilTheReplacementIsReady(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startSupervisor(t)
		w.stageChange(t)
		events := intentEvents(t)
		dir := t.TempDir()
		if err := machine.WriteRestartIntent(dir, &machine.RestartIntent{Reason: "first"}); err != nil {
			t.Fatal(err)
		}
		record := intentRecord(t)
		done := make(chan error, 1)
		go func() {
			done <- watchForOperatorIntents(t.Context(), dir, record, w.reboots, w.restarts, make(chan machine.ModulesIntent, 1))
		}()
		synctest.Wait()
		path := filepath.Join(dir, "restart-in-progress.yaml")
		if _, err := os.Stat(path); err != nil {
			t.Errorf("before READY=1, want a visible request: %v", err)
		}
		close(events)
		if err := <-done; err == nil {
			t.Error("lost watch returned no error")
		}
		intentEvents(t)
		ctx, cancel := context.WithCancel(t.Context())
		go func() {
			done <- watchForOperatorIntents(ctx, dir, record, w.reboots, w.restarts, make(chan machine.ModulesIntent, 1))
		}()
		w.sendReady(w.k3s(t, 0).pid())
		if _, err := os.Stat(path); err != nil {
			t.Errorf("after late READY=1 from the prior child, want a visible request: %v", err)
		}
		w.sendReady(w.k3s(t, 1).pid())
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("after READY=1 from the replacement, stat returned %v, want the request removed", err)
		}
		if got := w.starts(); got != 2 {
			t.Errorf("after reconnect, %d processes started, want 2", got)
		}
		cancel()
		<-done
	})
}

func TestAnUndeletableRestartRetriesOnlyRemoval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startSupervisor(t)
		w.stageChange(t)
		dir := t.TempDir()
		unremovableIntent(t, dir, "restart-intent.yaml")
		record := intentRecord(t)
		events := intentEvents(t)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			done <- watchForOperatorIntents(ctx, dir, record, w.reboots, w.restarts, make(chan machine.ModulesIntent, 1))
		}()
		t.Cleanup(func() { cancel(); <-done })
		synctest.Wait()
		w.sendReady(w.k3s(t, 1).pid())
		if got, err := record.tree.ReadRestartIntentNotDeleted(); got == "" || err != nil {
			t.Errorf("after READY=1, removal error is %q with %v, want the reported error", got, err)
		}
		w.stageCredentialsWithPassword(t, "later")
		events <- struct{}{}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if got := w.starts(); got != 2 {
			t.Errorf("after retrying the removal, %d processes started, want 2", got)
		}
		if err := os.Remove(filepath.Join(dir, "restart-in-progress.yaml", "stuck")); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if got, err := record.tree.ReadRestartIntentNotDeleted(); got != "" || err != nil {
			t.Errorf("after recovery, removal error is %q with %v, want it cleared", got, err)
		}
		if _, err := os.Stat(filepath.Join(dir, "restart-in-progress.yaml")); !os.IsNotExist(err) {
			t.Errorf("after retry, stat returned %v, want the restart removed", err)
		}
	})
}

func (w *supervisorWorld) assertRestartReleased(t *testing.T, dir string, starts int) {
	t.Helper()
	if got, err := machine.ReadRestartIntent(dir); got != nil || err != nil {
		t.Errorf("pending restart is %+v with %v, want none", got, err)
	}
	if got, err := machine.ReadRestartInProgress(dir); got != nil || err != nil {
		t.Errorf("restart in progress is %+v with %v, want none", got, err)
	}
	if got := w.starts(); got != starts {
		t.Errorf("started %d k3s processes, want %d", got, starts)
	}
}

func TestANoOpRestartReleasesBothStages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startSupervisor(t)
		dir := w.watchRestart(t, "a repeated request")
		w.assertRestartReleased(t, dir, 1)
	})
}

func TestARejectedRestartReleasesBothStages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startSupervisor(t)
		store := machine.ClusterManifests(w.root)
		if err := store.WriteStaged([]byte("kind: Nonsense\n")); err != nil {
			t.Fatal(err)
		}
		dir := w.watchRestart(t, "reject this document")
		if got, err := store.LoadRejection(); got == nil || err != nil {
			t.Errorf("rejection is %+v with %v, want the bad document rejected", got, err)
		}
		w.assertRestartReleased(t, dir, 1)
	})
}

func TestAPublicationFailureKeepsTheRestartVisible(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startSupervisor(t)
		creds, doc := w.stageChange(t)
		dir := w.watchRestart(t, "credentials and a feature")
		if err := os.Rename(w.published, w.published+".old"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(w.published, 0o700); err != nil {
			t.Fatal(err)
		}
		w.sendReady(w.k3s(t, 1).pid())
		if got, err := machine.ReadRestartInProgress(dir); got == nil || err != nil {
			t.Errorf("after the publication failed, restart is %+v with %v, want it held", got, err)
		}
		if got := w.record(t, "boot/clusterManifest"); got != "source=Proven\nhash="+machine.ManifestHash(w.previousCluster) {
			t.Errorf("after the publication failed, boot/clusterManifest is %q, want the previous hash", got)
		}
		if err := os.Remove(w.published); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		w.assertRestartReady(t, creds, doc)
		w.assertRestartReleased(t, dir, 2)
	})
}

func TestAnUnreadableModulesIntentDoesNotReachTheLoader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "modules-intent.yaml"), []byte("{invalid"), 0600); err != nil {
			t.Fatal(err)
		}
		record := intentRecord(t)
		intentEvents(t)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		loads := make(chan machine.ModulesIntent, 1)
		go func() {
			done <- watchForOperatorIntents(ctx, dir, record, nil, nil, loads)
		}()
		synctest.Wait()
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if len(loads) != 0 {
			t.Errorf("the loader got %d requests from an unreadable file, want none", len(loads))
		}
	})
}
