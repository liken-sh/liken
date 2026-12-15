package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/disruption"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/kubernetes/fakeapi"
	"github.com/liken-sh/liken/liken/machine"
)

// Watch every atomic rename. A second intent can replace the first
// under the same name or arrive after init has already taken it.
func observeIntents(t *testing.T) func(...string) {
	t.Helper()
	fd, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { unix.Close(fd) })
	// Each temporary file also raises IN_CREATE, separating identical
	// renames that the kernel would otherwise coalesce.
	if _, err = unix.InotifyAddWatch(fd, operatorRunDir, unix.IN_CREATE|unix.IN_MOVED_TO); err != nil {
		t.Fatal(err)
	}
	return func(want ...string) {
		t.Helper()
		var got []string
		buf := make([]byte, 65536)
		n, err := unix.Read(fd, buf)
		if err != nil && !errors.Is(err, unix.EAGAIN) {
			t.Fatal(err)
		}
		for i := 0; i < n; {
			mask := binary.NativeEndian.Uint32(buf[i+4:])
			size := int(binary.NativeEndian.Uint32(buf[i+12:]))
			i += unix.SizeofInotifyEvent
			if mask&unix.IN_MOVED_TO != 0 {
				got = append(got, unix.ByteSliceToString(buf[i:i+size]))
			}
			i += size
		}
		if !slices.Equal(got, want) {
			t.Errorf("published %q, want %q", got, want)
		}
	}
}

type changePass struct {
	*reader
	server *fakeapi.Server
	person disruption.Disruption
}

func changeMachine(t *testing.T, r *reader, change func(*machine.MachineSpec)) {
	t.Helper()
	m, err := r.machine("node-1")
	if err != nil {
		t.Fatal(err)
	}
	change(&m.Spec)
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err = r.client.RequestJSON(http.MethodPut, kubernetes.MachinesPath+"/node-1", raw, nil); err != nil {
		t.Fatal(err)
	}
}

// Each pass has a granted turn, a restart-class Cluster edit, and
// an expired drain. The fixture starts with a person's reboot request.
func newChangePass(t *testing.T, node map[string]any) changePass {
	t.Helper()
	prepareReboot(t)
	facts := labFacts()
	attachDisk(t, "vda")
	if err := os.Mkdir(filepath.Join(sysBlockRoot(), "vda", facts.Storage.ClusterState.Device), 0o755); err != nil {
		t.Fatal(err)
	}
	facts.Role, facts.Boot.Time = api.RoleFollower, &claimPassBoot
	facts.Boot.Modules = []string{"one", "two"}
	old := clusterDocument(t)
	facts.Boot.ClusterManifestHash = machine.ManifestHash(old)
	facts.Boot.ClusterManifestSource = machine.ManifestSourceProven
	factsTree = writeFacts(t, facts)
	if err := factsTree.WriteBootNetwork(facts.Boot.Network); err != nil {
		t.Fatal(err)
	}
	runningClusterPath = seedFile(t, string(old))
	fake := newGrantedTurnAPI(t, node)
	r := &reader{client: testClient(t, fake)}
	changeMachine(t, r, func(spec *machine.MachineSpec) {
		*spec = labMachine().Spec
		spec.Modules = []string{"one", "two"}
		spec.RebootPolicy = machine.RebootAuto
	})
	c, err := r.cluster("lab")
	if err != nil {
		t.Fatal(err)
	}
	c.Spec = decisionCluster().Spec
	c.Spec.Features = map[string]*cluster.FeatureConfig{"metrics-server": {}}
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if err = r.client.RequestJSON(http.MethodPut, kubernetes.ClustersPath+"/lab", raw, nil); err != nil {
		t.Fatal(err)
	}
	requests, err := r.requests("node-1")
	if err != nil || len(requests) != 1 {
		t.Fatalf("requests = %v, %v", requests, err)
	}
	fake.Forget()
	return changePass{r, fake, requests[0]}
}

func (p changePass) withdrawReboot(t *testing.T) {
	t.Helper()
	if err := p.client.RequestJSON(http.MethodDelete, requestPath(p.person.Metadata.Name), nil, nil); err != nil {
		t.Fatal(err)
	}
}

func TestARebootCoversAnEarlierRestartAndLoad(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newChangePass(t, expiredDrainNode())
		changeMachine(t, p.reader, func(s *machine.MachineSpec) { s.Modules = append(s.Modules, "three") })
		check := observeIntents(t)

		rebootPass(t, p.reader)
		rebootPass(t, p.reader)

		check("reboot-intent.yaml")
	})
}

func TestADemotionRebootsWithoutDrainingTwice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newChangePass(t, staleLeaderNode())
		check := observeIntents(t)

		rebootPass(t, p.reader)

		check("reboot-intent.yaml")
		if sent := p.server.Requests(); slices.Contains(sent, webEviction) || !slices.Contains(sent, "DELETE /api/v1/nodes/node-1") {
			t.Errorf("requests = %v, want a Node delete without an eviction", sent)
		}
	})
}

func TestARebootWaitsForAnUnreadableRegistryStore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newChangePass(t, expiredDrainNode())
		store := machine.RegistryCredentialsStore(stateDir)
		if err := os.MkdirAll(filepath.Join(store.Dir(), "staged.yaml"), 0755); err != nil {
			t.Fatal(err)
		}
		check := observeIntents(t)

		m, out := rebootPass(t, p.reader)

		check()
		if out.failureCount() == 0 || api.FindCondition(m.Status.Conditions, rebootRequestCondition).Reason == "RebootRequested" {
			t.Errorf("the pass reported a reboot or scheduled no retry after the failed stage read")
		}
	})
}

func (p changePass) own(t *testing.T) disruption.Disruption {
	t.Helper()
	d, err := p.requests("node-1")
	if err != nil {
		t.Fatal(err)
	}
	for _, request := range d {
		if request.Own() {
			return request
		}
	}
	t.Fatalf("no operator request in %+v", d)
	return disruption.Disruption{}
}

func TestAnApprovedPersonalRebootAppliesManualEdits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newChangePass(t, expiredDrainNode())
		changeMachine(t, p.reader, func(s *machine.MachineSpec) { s.RebootPolicy = machine.RebootManual })
		p.person.Spec.ApprovedHash = p.person.Spec.Hash
		if err := writeRequest(p.client, http.MethodPut, requestPath(p.person.Metadata.Name), &p.person); err != nil {
			t.Fatal(err)
		}
		check := observeIntents(t)

		rebootPass(t, p.reader)

		check("reboot-intent.yaml")
		if readStagedHash(machine.ClusterManifests(stateDir)) == "" {
			t.Error("the Cluster edit is missing")
		}
	})
}

func TestAModuleReorderChangesTheApprovalForAReboot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newChangePass(t, expiredDrainNode())
		p.withdrawReboot(t)
		changeMachine(t, p.reader, func(s *machine.MachineSpec) { s.RebootPolicy = machine.RebootManual })
		c, err := p.cluster("lab")
		if err != nil {
			t.Fatal(err)
		}
		c.Spec.Leaders = append(c.Spec.Leaders, "node-2")
		raw, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		if err = p.client.RequestJSON(http.MethodPut, kubernetes.ClustersPath+"/lab", raw, nil); err != nil {
			t.Fatal(err)
		}
		check := observeIntents(t)
		rebootPass(t, p.reader)
		check()
		d := p.own(t)
		d.Spec.ApprovedHash = d.Spec.Hash
		if err := writeRequest(p.client, http.MethodPut, requestPath(d.Metadata.Name), &d); err != nil {
			t.Fatal(err)
		}
		changeMachine(t, p.reader, func(s *machine.MachineSpec) { s.Modules = []string{"two", "one"} })

		rebootPass(t, p.reader)

		check()
		next := p.own(t)
		if next.Spec.Hash == d.Spec.Hash || !strings.Contains(next.Spec.Reason, fmt.Sprintf("%.12s", readStagedHash(machineFiles.store))) {
			t.Errorf("request = %+v, want a new approval covering the module reorder", next.Spec)
		}
	})
}

func TestARestartKeepsItsInputsThroughPodReplacement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newChangePass(t, expiredDrainNode())
		p.withdrawReboot(t)
		if err := factsTree.WriteRestartProtocol(); err != nil {
			t.Fatal(err)
		}
		changeMachine(t, p.reader, func(s *machine.MachineSpec) { s.Modules = append(s.Modules, "three") })
		check := observeIntents(t)
		rebootPass(t, p.reader)
		check("restart-intent.yaml")
		if err := machine.TakeRestartIntent(operatorRunDir); err != nil {
			t.Fatal(err)
		}
		check(machine.RestartInProgressFile)
		store := machine.ClusterManifests(stateDir)
		staged, err := store.LoadStaged()
		if err != nil || staged == nil {
			t.Fatalf("staged Cluster = %q (%v)", staged, err)
		}
		c, err := p.cluster("lab")
		if err != nil {
			t.Fatal(err)
		}
		c.Spec.Features = nil
		raw, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		if err = p.client.RequestJSON(http.MethodPut, kubernetes.ClustersPath+"/lab", raw, nil); err != nil {
			t.Fatal(err)
		}

		m, _ := rebootPass(t, &reader{client: p.client})

		check()
		if got := readStagedHash(store); got != machine.ManifestHash(staged) || m.Status.Phase != api.PhaseUpdating {
			t.Fatalf("stage = %q, phase = %s, want the original bytes until readiness", got, m.Status.Phase)
		}
		runningClusterPath = seedFile(t, string(staged))
		if err := factsTree.WriteBootClusterManifest(machine.ManifestSourceStaged, machine.ManifestHash(staged)); err != nil {
			t.Fatal(err)
		}
		if err := machine.ClearRestartInProgress(operatorRunDir); err != nil {
			t.Fatal(err)
		}
		rebootPass(t, p.reader)
		check("restart-intent.yaml")
		if got := readStagedHash(store); got != machine.ManifestHash(clusterDocument(t)) {
			t.Errorf("staged %s, want the subsequent edit", got)
		}
	})
}

func TestAHoldDefersDemotionAndRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		node := expiredDrainNode()
		node["metadata"].(map[string]any)["labels"] = map[string]any{"node-role.kubernetes.io/control-plane": "true"}
		p := newChangePass(t, node)
		p.person.Spec.Hold = true
		if err := writeRequest(p.client, http.MethodPut, requestPath(p.person.Metadata.Name), &p.person); err != nil {
			t.Fatal(err)
		}
		check := observeIntents(t)

		rebootPass(t, p.reader)

		check()
		requests, err := p.requests("node-1")
		if err != nil || !slices.ContainsFunc(requests, func(d disruption.Disruption) bool { return d.Held() }) || slices.Contains(p.server.Requests(), "DELETE /api/v1/nodes/node-1") {
			t.Errorf("requests = %+v, err = %v, want Held with no Node delete", requests, err)
		}
		// The requester is already working on the drained Node. A
		// policy edit cannot release that hold or free up the budget.
		changeMachine(t, p.reader, func(s *machine.MachineSpec) { s.RebootPolicy = machine.RebootManual })
		m, _ := rebootPass(t, p.reader)
		check()
		if m.Status.Phase != api.PhaseUpdating {
			t.Errorf("lost held turn after policy change, phase %s", m.Status.Phase)
		}
		cleanup := p.own(t)
		cleanup.Spec.ApprovedHash = cleanup.Spec.Hash
		if err := writeRequest(p.client, http.MethodPut, requestPath(cleanup.Metadata.Name), &cleanup); err != nil {
			t.Fatal(err)
		}
		rebootPass(t, p.reader)
		check()
		if slices.Contains(p.server.Requests(), "DELETE /api/v1/nodes/node-1") {
			t.Error("approved cleanup deleted the held Node")
		}
	})
}

func (p changePass) declareCredentials(t *testing.T) {
	t.Helper()
	raw, err := json.Marshal(dockerConfigSecret(waitingCredentialsConfig))
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err = json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	obj["metadata"] = map[string]any{"name": kubernetes.RegistryCredentialsSecret}
	raw, err = json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.client.RequestJSON(http.MethodPost, "/api/v1/namespaces/liken-system/secrets", raw, nil); err != nil {
		t.Fatal(err)
	}
}

func TestALateStageFailureKeepsTheEarlierWriteAndBlocksTheReboot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newChangePass(t, expiredDrainNode())
		p.declareCredentials(t)
		dir := machine.RegistryCredentialsStore(stateDir).Dir()
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		readOnly(t, dir)
		check := observeIntents(t)

		m, out := rebootPass(t, p.reader)

		check()
		if got := readStagedHash(machine.ClusterManifests(stateDir)); got == "" || out.failureCount() == 0 {
			t.Errorf("cluster stage = %q and failures = %v, want an intact Cluster stage and a retry", got, out.failures)
		}
		if c := api.FindCondition(m.Status.Conditions, "CredentialsConverged"); c == nil || c.Reason != "StagingFailed" {
			t.Errorf("CredentialsConverged = %+v, want StagingFailed", c)
		}
	})
}

func TestNoIntentWhenInputsChangeDuringTheClaim(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*testing.T, changePass)
	}{
		{"withdrawn reboot", func(t *testing.T, p changePass) { p.withdrawReboot(t) }},
		{"cluster target", func(t *testing.T, p changePass) {
			c, err := p.cluster("lab")
			if err != nil {
				t.Error(err)
				return
			}
			c.Spec.Version = "0.3.0"
			raw, err := json.Marshal(c)
			if err != nil {
				t.Error(err)
				return
			}
			if err = p.client.RequestJSON(http.MethodPut, kubernetes.ClustersPath+"/lab", raw, nil); err != nil {
				t.Error(err)
			}
		}},
		{"staged bytes", func(t *testing.T, p changePass) {
			if err := machine.ClusterManifests(stateDir).WriteStaged([]byte("newer")); err != nil {
				t.Error(err)
			}
		}},
		{"running boot", func(t *testing.T, p changePass) {
			if err := factsTree.WriteBootTime(&testNow); err != nil {
				t.Error(err)
			}
		}},
		{"credentials", func(t *testing.T, p changePass) { p.declareCredentials(t) }},
		{"hold", func(t *testing.T, p changePass) {
			p.person.Spec.Hold = true
			if err := writeRequest(p.client, http.MethodPut, requestPath(p.person.Metadata.Name), &p.person); err != nil {
				t.Error(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := newChangePass(t, expiredDrainNode())
				changed := false
				client := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if !changed && r.Method == http.MethodPut && r.URL.Path == kubernetes.MachinesPath+"/node-1/status" {
						changed = true
						tc.change(t, p)
					}
					p.server.ServeHTTP(w, r)
				}))
				check := observeIntents(t)

				m, out := rebootPass(t, &reader{client: client})

				check()
				if c := api.FindCondition(m.Status.Conditions, rebootRequestCondition); c == nil || c.Reason != "InputsChanged" || out.failureCount() == 0 {
					t.Errorf("reboot condition = %+v and failures = %v, want a retry", c, out.failures)
				}
			})
		})
	}
}

func TestARefusedIntentCannotReportARebootOrRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newChangePass(t, expiredDrainNode())
		readOnly(t, operatorRunDir)
		check := observeIntents(t)

		m, out := rebootPass(t, p.reader)

		check()
		if out.failureCount() == 0 || slices.ContainsFunc(m.Status.Conditions, func(c api.Condition) bool { return c.Reason == "RebootRequested" || c.Reason == "RestartRequested" }) {
			t.Errorf("failed intent reported as sent, failures = %v", out.failures)
		}
	})
}
