package main

import (
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/liken/machine"
)

func (w *supervisorWorld) renderCurrentCredentials(t *testing.T) {
	t.Helper()
	registriesTempPath(t)
	w.state.renderRegistries = renderRegistriesConfig
	w.state.creds = chooseRegistryCredentials(w.root, true, &machine.BootStatus{})
	if _, ok := renderRegistriesConfig(w.state.clusterDoc, w.state.creds); !ok {
		t.Fatal("could not render the current credentials")
	}
}

func (w *supervisorWorld) removeCredentials(t *testing.T) string {
	t.Helper()
	raw, hash, err := machine.RenderRegistryCredentials(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := machine.RegistryCredentialsStore(w.root).WriteStaged(raw); err != nil {
		t.Fatal(err)
	}
	return hash
}

func TestRemovingTheLastCredentialSurvivesCleanupAndReboot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startSupervisor(t)
		w.renderCurrentCredentials(t)
		empty := w.removeCredentials(t)

		w.restart("remove the last credential")
		w.sendReady(w.k3s(t, 1).pid())

		if _, err := os.Stat(registriesConfigPath); !os.IsNotExist(err) {
			t.Errorf("stat returned %v, want registries.yaml removed", err)
		}
		if got := w.record(t, "boot/credentials"); got != "source=Staged\nhash="+empty {
			t.Errorf("after READY=1, boot/credentials is %q, want the empty document %s", got, empty)
		}
		if err := machine.RegistryCredentialsStore(w.root).WithdrawStaged(); err != nil {
			t.Fatal(err)
		}
		var boot machine.BootStatus
		chooseRegistryCredentials(w.root, true, &boot)
		if boot.CredentialsHash != empty {
			t.Errorf("the next boot chose %q, want the empty document %s", boot.CredentialsHash, empty)
		}
	})
}

func TestARegistryWriteFailureDefersTheWholeRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startSupervisor(t)
		w.renderCurrentCredentials(t)
		creds, doc := w.stageChange(t)
		dir := filepath.Dir(registriesConfigPath)
		if err := os.Rename(dir, dir+".away"); err != nil {
			t.Fatal(err)
		}

		w.watchRestart(t, "credentials and a feature")
		if got := w.starts(); got != 1 {
			t.Errorf("after a failed write, %d processes started, want only the original k3s", got)
		}
		w.sendReady(w.k3s(t, w.starts()-1).pid())
		w.assertPreviousRun(t, "after a failed registry write")
		if got, err := machine.ClusterManifests(w.root).LoadAttempted(); got != "" || err != nil {
			t.Errorf("after a failed write, attempted is %q with %v, want the cluster change untried", got, err)
		}

		if err := os.Rename(dir+".away", dir); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		w.sendReady(w.k3s(t, 1).pid())
		w.assertRestartReady(t, creds, doc)
	})
}

func TestARegistryProofFailureRetriesWithoutAnotherRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startSupervisor(t)
		w.renderCurrentCredentials(t)
		creds, doc := w.stageChange(t)
		w.restart("rotate credentials")
		path := filepath.Join(machine.RegistryCredentialsStore(w.root).Dir(), "proven.yaml")
		if err := os.Rename(path, path+".old"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}

		w.sendReady(w.k3s(t, 1).pid())
		if got := w.record(t, "boot/credentials"); got != "source=Proven\nhash="+w.previousCreds {
			t.Errorf("after a failed proof write, boot/credentials is %q, want the previous credentials", got)
		}

		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if got := w.starts(); got != 2 {
			t.Errorf("after retrying the proof, %d processes started, want 2", got)
		}
		w.assertRestartReady(t, creds, doc)
	})
}

func TestAFailedRegistryRemovalPreservesTheLastCredential(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startSupervisor(t)
		w.renderCurrentCredentials(t)
		empty := w.removeCredentials(t)
		if err := os.Rename(registriesConfigPath, registriesConfigPath+".old"); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(registriesConfigPath, "stuck"), 0o700); err != nil {
			t.Fatal(err)
		}
		dir := w.watchRestart(t, "remove the last credential")
		w.assertPreviousRun(t, "after a failed removal")
		if got := w.starts(); got != 1 {
			t.Errorf("after a failed removal, %d processes started, want the original child", got)
		}
		if err := os.Remove(filepath.Join(registriesConfigPath, "stuck")); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		w.sendReady(w.k3s(t, 1).pid())
		w.assertRestartReleased(t, dir, 2)
		if got, err := machine.RegistryCredentialsStore(w.root).LoadProven(); err != nil || machine.ManifestHash(got) != empty {
			t.Errorf("after recovery, proven hash is %q with %v, want %q", machine.ManifestHash(got), err, empty)
		}
	})
}
