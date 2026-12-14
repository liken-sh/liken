package main

import (
	"bytes"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/machine"
)

func (p changePass) rememberStage(t *testing.T, condition string, raw []byte) {
	t.Helper()
	if condition == "" {
		return
	}
	m, err := p.machine("node-1")
	if err != nil {
		t.Fatal(err)
	}
	m.Status.Pending = slices.DeleteFunc(m.Status.Pending, func(entry machine.PendingDisruption) bool {
		return entry.Condition == condition
	})
	m.Status.Pending = append(m.Status.Pending, machine.PendingDisruption{
		Condition: condition, Kind: machine.DisruptionRestart, Hash: machine.ManifestHash(raw),
	})
	if _, err := p.writeStatus(m, &m.Status); err != nil {
		t.Fatal(err)
	}
}

func TestRecoveryChecksTheReservedDocuments(t *testing.T) {
	for _, tc := range []struct {
		name      string
		store     func(string) machine.ManifestStore
		condition string
		raw       string
		want      string
	}{
		{"stale Cluster", machine.ClusterManifests, "", "kind: Cluster", "staged cluster document"},
		{"malformed Cluster", machine.ClusterManifests, "ClusterConverged", "broken", "invalid staged Cluster"},
		{"another Cluster", machine.ClusterManifests, "ClusterConverged", "kind: Cluster\nmetadata:\n  name: another", "another Cluster"},
		{"stale credentials", machine.RegistryCredentialsStore, "", "kind: RegistryCredentials", "staged registry credentials"},
		{"malformed credentials", machine.RegistryCredentialsStore, "CredentialsConverged", "broken", "staged registry credentials are invalid"},
		{"another Machine", machine.MachineManifests, "SpecConverged", "kind: Machine\nmetadata:\n  name: another", "another Machine"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := waitingRestart(t, machine.K3sRestartWaiting)
				p.requestRecovery(t)
				store := tc.store(stateDir)
				raw := []byte(tc.raw)
				if err := store.WriteStaged(raw); err != nil {
					t.Fatal(err)
				}
				p.rememberStage(t, tc.condition, raw)
				check := observeIntents(t)

				m, _ := rebootPass(t, p.reader)

				check()
				if c := api.FindCondition(m.Status.Conditions, rebootRequestCondition); c == nil || c.Reason != "StagingFailed" || !strings.Contains(c.Message, tc.want) {
					t.Errorf("reboot = %+v, want the refusal to name %q", c, tc.want)
				}
				if after, err := store.LoadStaged(); err != nil || !bytes.Equal(raw, after) {
					t.Errorf("the operator changed the reserved document (%v)", err)
				}
			})
		})
	}
}

func TestRecoveryLeavesTheRestartCredentialsInPlaceAfterASecretEdit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newChangePass(t, expiredDrainNode())
		p.declareCredentials(t)
		p.awaitRestart(t, machine.K3sRestartWaiting)
		p.requestRecovery(t)
		store := machine.RegistryCredentialsStore(stateDir)
		raw, err := store.LoadStaged()
		if err != nil || len(raw) == 0 {
			t.Fatalf("missing staged credentials (%v)", err)
		}
		if err = p.client.RequestJSON(http.MethodDelete, kubernetes.RegistryCredentialsSecretPath, nil, nil); err != nil {
			t.Fatal(err)
		}
		check := observeIntents(t)

		rebootPass(t, p.reader)
		time.Sleep(6 * time.Minute)
		rebootPass(t, p.reader)

		check("reboot-intent.yaml")
		if after, err := store.LoadStaged(); err != nil || !bytes.Equal(after, raw) {
			t.Errorf("the operator changed the restart credentials (%v)", err)
		}
	})
}

func TestARecoveryCannotReuseARejectedCluster(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := waitingRestart(t, machine.K3sRestartWaiting)
		p.requestRecovery(t)
		store := machine.ClusterManifests(stateDir)
		raw, err := store.LoadStaged()
		if err != nil {
			t.Fatal(err)
		}
		if err = store.Reject(machine.NewRejection(raw, "trial failed", time.Now())); err != nil {
			t.Fatal(err)
		}
		if err = store.WriteStaged(raw); err != nil {
			t.Fatal(err)
		}
		check := observeIntents(t)

		m, _ := rebootPass(t, p.reader)

		check()
		if c := api.FindCondition(m.Status.Conditions, rebootRequestCondition); c == nil || !strings.Contains(c.Message, "init rejected") {
			t.Errorf("reboot = %+v, want the rejection", c)
		}
	})
}

func TestRecoveryChecksReleaseAgainstTheCatalogAndProvenSlot(t *testing.T) {
	live := clusterWithTarget("0.2.0")
	digest := live.Spec.Releases.Entry("0.2.0").Digest
	for _, tc := range []struct {
		name, running, digest, attempted, want string
	}{
		{"eligible", "0.1.0", digest, "", ""},
		{"changed digest", "0.1.0", "sha256:changed", "", "cannot be used for target"},
		{"unproven version", "0.1.5", digest, "", "not the proven release"},
		{"outstanding trial", "0.1.0", digest, "trial", "still outstanding"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, _ := stagedStore(t, "0.2.0", tc.digest)
			if err := store.WriteAttempted(tc.attempted); err != nil {
				t.Fatal(err)
			}
			staged := readDocument(store, "system release", "VersionConverged", nil)
			facts := slotBackedFacts(tc.running, "A")

			err := staged.checkRecoveryRelease(live, facts)

			if (tc.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tc.want)) {
				t.Errorf("recovery = %v, want %q", err, tc.want)
			}
			if after := readStagedHash(store); after != staged.before {
				t.Errorf("release changed from %q to %q", staged.before, after)
			}
		})
	}
}

func TestRecoveryWaitsForAHoldEvenWhenTheListFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := waitingRestart(t, machine.K3sRestartDidNotStop)
		p.person.Spec.Hold = true
		p.requestRecovery(t)
		check := observeIntents(t)

		rebootPass(t, p.reader)
		time.Sleep(6 * time.Minute)
		m, _ := rebootPass(t, p.reader)

		check()
		if c := api.FindCondition(m.Status.Conditions, rebootRequestCondition); c == nil || c.Reason != "Held" {
			t.Errorf("reboot = %+v, want Held after draining", c)
		}
		client := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == kubernetes.DisruptionsPath {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			p.server.ServeHTTP(w, r)
		}))

		m, out := rebootPass(t, &reader{client: client})

		check()
		if c := api.FindCondition(m.Status.Conditions, rebootRequestCondition); c == nil || c.Reason != "RequestsUnavailable" || out.failureCount() == 0 {
			t.Errorf("reboot = %+v, want RequestsUnavailable and a retry", c)
		}
	})
}
