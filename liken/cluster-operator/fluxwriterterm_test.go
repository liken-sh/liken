package main

import (
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
)

func TestFluxTermNeedsTheActualPodUIDAndTheLiveLease(t *testing.T) {
	f := writerFixture(t)
	r := f.reader()
	t.Setenv("LIKEN_POD_UID", "")
	if _, err := currentFluxTerm(r.client, f.lease.Holder); err == nil {
		t.Fatal("old pod template allowed transfer")
	}
	t.Setenv("LIKEN_POD_UID", f.lease.PodUID)
	if _, err := currentFluxTerm(r.client, "former"); err == nil {
		t.Fatal("wrong holder allowed transfer")
	}
	if term, err := currentFluxTerm(r.client, f.lease.Holder); err != nil || term != f.lease {
		t.Fatalf("got %+v %v, want %+v", term, err, f.lease)
	}
	manifest, err := os.ReadFile("manifests/cluster-operator.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"name: LIKEN_POD_UID", "fieldPath: metadata.uid"} {
		if !strings.Contains(string(manifest), s) {
			t.Errorf("missing %q in operator template", s)
		}
	}
}

func TestTheFluxWriterRechecksAfterReadingTheTarget(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*writerAPI)
	}{
		{"Lease UID", func(f *writerAPI) { f.lease.LeaseUID = "replacement" }},
		{"holder", func(f *writerAPI) { f.lease.Holder = "next" }},
		{"transitions", func(f *writerAPI) { f.lease.Transitions++ }},
		{"Cluster UID", func(f *writerAPI) { f.doc.Metadata.UID = "replacement" }},
		{"approval lost", func(f *writerAPI) { f.doc.Status.FluxSyncTransfer.ApprovedID = "" }},
		{"active lost", func(f *writerAPI) { f.doc.Status.FluxSyncTransfer.ActiveID = "" }},
		{"adopted changed", func(f *writerAPI) { f.doc.Status.FluxSyncTransfer.AdoptedID = handoffID }},
		{"Cluster spec", func(f *writerAPI) { f.doc.Spec.Features = nil }},
		{"transfer lost", func(f *writerAPI) { f.doc.Spec.FluxSyncTransfer = nil }},
		{"lease denied", func(f *writerAPI) { f.denied = leasesPath + "/" + leaseName }},
		{"cluster denied", func(f *writerAPI) { f.denied = clusterPath("lab") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := writerFixture(t)
			doc := *f.doc
			term := f.lease
			h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				f.ServeHTTP(w, r)
				if r.Method == http.MethodGet && r.URL.Path == targetURL {
					tc.change(f)
				}
			})
			r := &fleetReader{client: testClient(t, h)}
			got := r.writeFluxSync(&doc, term)
			if got == nil || got.Status != api.ConditionFalse || len(f.attempts) != 0 {
				t.Fatalf("stale write: %+v %v", got, f.attempts)
			}
		})
	}
}

func TestTheFluxWriterRequiresCommittedActivation(t *testing.T) {
	f := writerFixture(t)
	r := f.reader()
	f.doc.Status.FluxSyncTransfer = cluster.FluxSyncTransferStatus{ApprovedID: handoffID}
	if got := f.step(r); got.Status != api.ConditionFalse || len(f.attempts) > 0 {
		t.Fatalf("approval alone permitted a stamp: %+v %v", got, f.attempts)
	}
}

func TestTheFluxWriterFencesALatePatchWithTheSuccessorsStamp(t *testing.T) {
	f := writerFixture(t)
	r := f.reader()
	f.settle(r)
	f.target.spec()["path"] = "./old"
	g := newRequestBlocker(f, http.MethodPatch, targetURL, true)
	paused := &fleetReader{client: testClient(t, g)}
	if got := f.step(paused); got.Status != api.ConditionFalse || !g.caught {
		t.Fatalf("got %+v, want abandoned patch", got)
	}
	f.lease = fluxTerm{Holder: "b", LeaseUID: "lease", Transitions: 2, PodUID: "pod-b"}
	f.target.spec()["path"] = "./"
	f.settle(r)
	g.release()
	if f.conflicts != 1 || f.target.annotations()[termKey] != f.source.annotations()[termKey] {
		t.Fatal("the old request could overwrite the current term")
	}
}

// A spec edit can leave two requests from one election racing each
// other. Let the first time out and apply it after the next edit.
func (f *writerAPI) until(r *fleetReader, done func() bool) {
	f.t.Helper()
	for range 8 {
		if done() {
			return
		}
		f.step(r)
	}
	f.t.Fatalf("the operator did not reach the expected state after %v", f.attempts)
}

func (f *writerAPI) revertSource() {
	f.doc.Spec.Features = fluxCluster().Spec.Features
	f.doc.Metadata.Generation++
}

func (f *writerAPI) abandonPatch(path string) *requestBlocker {
	f.t.Helper()
	held := newRequestBlocker(f, http.MethodPatch, path, true)
	paused := &fleetReader{client: testClient(f.t, held)}
	if got := f.step(paused); got.Status != api.ConditionFalse || !held.caught {
		f.t.Fatalf("got %+v, want abandoned PATCH %s", got, path)
	}
	return held
}

func TestTheFluxWriterFencesALateSourceAfterARevert(t *testing.T) {
	f := writerFixture(t)
	r := f.reader()
	f.settle(r)
	f.changeSource()
	f.until(r, func() bool { return f.target.spec()["suspend"] == true })
	held := f.abandonPatch(sourceURL)
	f.revertSource()
	f.settle(r)
	held.release()
	if f.conflicts != 1 || f.source.spec()["ref"].(map[string]any)["branch"] != "main" || f.target.spec()["suspend"] == true {
		t.Fatalf("a late source edit could run the old path against the new repository: %v", f.attempts)
	}
}

func TestTheFluxWriterFencesALateResumeWhileTheRevertWaits(t *testing.T) {
	f := writerFixture(t)
	r := f.reader()
	f.settle(r)
	f.changeSource()
	f.until(r, func() bool { return f.source.spec()["ref"].(map[string]any)["branch"] == "next" })
	f.source.ready("next@sha1:001")
	held := f.abandonPatch(targetURL)
	f.revertSource()
	f.until(r, func() bool { return f.source.spec()["ref"].(map[string]any)["branch"] == "main" })
	held.release()
	if f.conflicts != 1 || f.target.spec()["suspend"] != true || f.target.spec()["path"] != "." {
		t.Fatalf("a late resume changed the suspended path: %+v", f.target)
	}
	f.source.ready("main@sha1:002")
	f.settle(r)
}
