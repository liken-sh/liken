package main

import (
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/machine"
)

func TestAnUnreadableHostRequestPreventsASecondIntent(t *testing.T) {
	for _, name := range []string{"reboot-intent.yaml", "restart-intent.yaml", machine.RestartInProgressFile, "modules-intent.yaml"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := newChangePass(t, expiredDrainNode())
				path := filepath.Join(operatorRunDir, name)
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
				check := observeIntents(t)
				m, out := rebootPass(t, p.reader)
				check()
				if c := api.FindCondition(m.Status.Conditions, rebootRequestCondition); c == nil || c.Reason != "HostBusy" || out.failureCount() == 0 {
					t.Fatalf("unreadable %s gave %+v, want a retry", name, c)
				}
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				rebootPass(t, p.reader)
				check("reboot-intent.yaml")
			})
		})
	}
}

func TestAQueuedRestartReservesTheClusterBeforeInitReadsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newChangePass(t, expiredDrainNode())
		original := clusterDocument(t)
		store := machine.ClusterManifests(stateDir)
		if err := store.WriteStaged(original); err != nil {
			t.Fatal(err)
		}
		if err := machine.WriteRestartIntent(operatorRunDir, &machine.RestartIntent{Reason: "apply the Cluster"}); err != nil {
			t.Fatal(err)
		}
		check := observeIntents(t)
		rebootPass(t, p.reader)
		check()
		if hash := readStagedHash(store); hash != machine.ManifestHash(original) {
			t.Errorf("the pending restart lost its stage, got %s", hash)
		}
	})
}
