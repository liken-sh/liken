package main

import (
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/liken/api"
	"sigs.k8s.io/yaml"
)

func (f *writerAPI) changeSource() {
	cfg := *f.doc.Spec.Features["flux"]
	cfg["branch"] = "next"
	cfg["path"] = "./fleet"
	cfg["prune"] = "false"
	f.doc.Metadata.Generation++
}

func TestTheFluxWriterWaitsForTheNewArtifactBeforeChangingThePath(t *testing.T) {
	f := writerFixture(t)
	r := f.reader()
	f.settle(r)
	f.changeSource()
	f.until(r, func() bool { return f.target.spec()["suspend"] == true })
	if f.target.spec()["suspend"] != true || f.target.annotations()[suspensionKey] != handoffID || f.source.spec()["ref"].(map[string]any)["branch"] != "main" {
		t.Fatal("changed source without first suspending the old sync")
	}
	f.step(r)
	if f.source.spec()["ref"].(map[string]any)["branch"] != "next" || f.target.spec()["path"] != "." {
		t.Fatal("expected source change only")
	}
	f.lease = fluxTerm{Holder: "b", LeaseUID: "lease", Transitions: 2, PodUID: "pod-b"}
	for range 4 {
		f.step(r)
	}
	if f.target.spec()["suspend"] != true || f.target.spec()["path"] != "." {
		t.Fatal("old Ready condition unlocked the sync")
	}
	f.source.ready("")
	if got := f.step(r); got.Status != api.ConditionUnknown || f.target.spec()["suspend"] != true {
		t.Fatal("empty artifact unlocked the sync")
	}
	f.source.ready("next@sha1:001")
	f.settle(r)
	if f.target.spec()["path"] != "./fleet" || f.target.spec()["prune"] != false || f.target.spec()["suspend"] == true || f.target.annotations()[suspensionKey] != nil {
		t.Fatalf("successor did not finish the change: %+v", f.target)
	}
}

func TestTheFluxWriterLeavesManualSuspensionInEffect(t *testing.T) {
	f := writerFixture(t)
	f.target.spec()["suspend"] = true
	r := f.reader()
	f.settle(r)
	f.changeSource()
	f.until(r, func() bool { return f.source.spec()["ref"].(map[string]any)["branch"] == "next" })
	f.source.ready("next@sha1:001")
	f.settle(r)
	if f.target.spec()["suspend"] != true || f.target.spec()["path"] != "./fleet" || f.target.annotations()[suspensionKey] != nil {
		t.Fatalf("took ownership of a manual suspension: %+v", f.target)
	}
}

func TestTheFluxWriterRejectsForeignReplacements(t *testing.T) {
	f := writerFixture(t)
	r := f.reader()
	f.settle(r)
	f.source = syncSource("someone")
	f.attempts = nil
	if got := f.step(r); got.Status != api.ConditionFalse || len(f.attempts) > 0 {
		t.Fatalf("foreign object overwritten: %+v %v", got, f.attempts)
	}
}

func TestTheFluxWriterCreatesASuspendedReplacementAndChecksTheArtifact(t *testing.T) {
	f := writerFixture(t)
	r := f.reader()
	f.settle(r)
	f.target, f.source = nil, nil
	f.attempts = nil
	f.step(r)
	f.step(r)
	if f.source == nil || f.target != nil || len(f.attempts) != 1 || f.attempts[0] != "POST "+sourceObjects {
		t.Fatalf("did not wait for source readiness: %v", f.attempts)
	}
	f.source.ready("main@sha1:000")
	f.step(r)
	if f.target == nil || f.target.spec()["suspend"] != true || f.target.annotations()[suspensionKey] != handoffID || f.target.spec()["sourceRef"].(map[string]any)["namespace"] != nil {
		t.Fatalf("created unsafe sync: %+v", f.target)
	}
	f.settle(r)
	if f.target.spec()["suspend"] == true {
		t.Fatal("sync never resumed")
	}
}

func TestTheFluxWriterCanReceiveALateCreateFromAFormerLeader(t *testing.T) {
	f := writerFixture(t)
	r := f.reader()
	f.settle(r)
	f.target = nil
	g := newRequestBlocker(f, http.MethodPost, syncObjects, true)
	old := &fleetReader{client: testClient(t, g)}
	if got := f.step(old); got.Status != api.ConditionFalse || !g.caught {
		t.Fatalf("got %+v, want abandoned create", got)
	}
	f.lease = fluxTerm{Holder: "b", LeaseUID: "lease", Transitions: 2, PodUID: "pod-b"}
	f.changeSource()
	f.step(r)
	g.release()
	if f.target == nil || f.target.spec()["suspend"] != true {
		t.Fatal("former leader created an active sync")
	}
	for range 5 {
		f.step(r)
	}
	if f.target.spec()["suspend"] != true || f.source.spec()["ref"].(map[string]any)["branch"] != "next" {
		t.Fatal("successor resumed the obsolete sync")
	}
	f.source.ready("next@sha1:001")
	f.settle(r)
	if f.target.spec()["suspend"] == true || f.target.spec()["path"] != "./fleet" || f.target.spec()["prune"] != false {
		t.Fatalf("replacement did not converge: %+v", f.target)
	}
}

func TestTheFluxWriterRightsStayInTheFeatureNamespace(t *testing.T) {
	file, err := os.ReadFile("../flux/manifests/flux-system.yaml")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, doc := range strings.Split(string(file), "\n---\n") {
		var role struct {
			Kind     string
			Metadata struct{ Namespace string }
			Rules    []struct{ APIGroups, Resources, ResourceNames, Verbs []string }
		}
		if err := yaml.Unmarshal([]byte(doc), &role); err != nil {
			t.Fatal(err)
		}
		for _, rule := range role.Rules {
			for _, resource := range rule.Resources {
				if resource != "gitrepositories" && resource != "kustomizations" {
					continue
				}
				if role.Kind != "Role" || role.Metadata.Namespace != "flux-system" {
					t.Fatalf("grant outside flux-system for %s", resource)
				}
				switch {
				case slices.Equal(rule.Verbs, []string{"create"}) && len(rule.ResourceNames) == 0:
					seen[resource+" create"]++
				case slices.Equal(rule.Verbs, []string{"list", "watch"}) && slices.Equal(rule.ResourceNames, []string{"flux-system"}):
					seen[resource+" watch"]++
				default:
					t.Fatalf("unexpected grant for %s: %+v", resource, rule)
				}
			}
		}
	}
	for _, grant := range []string{"gitrepositories create", "kustomizations create", "gitrepositories watch", "kustomizations watch"} {
		if seen[grant] != 1 {
			t.Errorf("got %d grants for %s, want one", seen[grant], grant)
		}
	}
}

func TestTheFluxWriterWakesForArtifactsWithoutPollingWhenSettled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := writerFixture(t)
		f.settle(f.reader())
		l := newFluxLab(t)
		l.edit(t, sourceObjects, f.source, 1)
		l.edit(t, syncObjects, f.target, 1)
		l.reads.trackFlux(true, true)
		synctest.Wait()
		l.objects.Forget()
		if got := l.reads.writeFluxSync(f.doc, f.lease); got.Status != api.ConditionTrue {
			t.Fatalf("settled cache returned %+v", got)
		}
		if sent := l.objects.Requests(); len(sent) != 0 {
			t.Fatalf("settled cache sent %v", sent)
		}
		clearWake(l.wakes)
		f.source.ready("main@sha1:002")
		l.edit(t, sourceObjects, f.source, 1)
		if len(l.wakes) == 0 {
			t.Fatal("new source artifact did not wake the active writer")
		}
	})
}

func TestTheFluxWriterRestoresItsSuspensionWhileTheSourceIsPending(t *testing.T) {
	f := writerFixture(t)
	r := f.reader()
	f.settle(r)
	f.changeSource()
	f.until(r, func() bool { return f.source.spec()["ref"].(map[string]any)["branch"] == "next" })
	f.target.spec()["suspend"] = false
	f.step(r)
	if f.target.spec()["suspend"] != true || f.target.spec()["path"] != "." {
		t.Fatalf("operator left its sync running while the new artifact was unavailable: %+v", f.target)
	}
}

func TestTheFluxWriterReportsARefusedPatchAndRecovers(t *testing.T) {
	f := writerFixture(t)
	denied := &fleetReader{client: testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch {
			http.Error(w, "details of the object", http.StatusForbidden)
			return
		}
		f.ServeHTTP(w, r)
	}))}
	got := f.step(denied)
	if got.Status != api.ConditionFalse || !strings.Contains(got.Message, "permission") || strings.Contains(got.Message, "details") || len(f.attempts) > 0 {
		t.Fatalf("unexpected refusal %+v", got)
	}
	f.settle(f.reader())
}
