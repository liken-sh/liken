package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
	jsonpatch "gopkg.in/evanphx/json-patch.v4"
)

const (
	sourceURL     = sourceObjects + "/flux-system"
	targetURL     = syncObjects + "/flux-system"
	handoffID     = "456a0000-0000-4000-8000-000000000001"
	transferKey   = "liken.sh/flux-sync-transfer"
	termKey       = "liken.sh/flux-sync-term"
	suspensionKey = "liken.sh/flux-sync-suspension"
)

type writerObject map[string]any

func (o writerObject) metadata() map[string]any { return o["metadata"].(map[string]any) }
func (o writerObject) annotations() map[string]any {
	return o.metadata()["annotations"].(map[string]any)
}
func (o writerObject) spec() map[string]any { return o["spec"].(map[string]any) }
func (o writerObject) ready(revision string) {
	gen := o.metadata()["generation"]
	o["status"] = map[string]any{
		"observedGeneration": gen,
		"artifact":           map[string]any{"revision": revision},
		"conditions":         []map[string]any{{"type": "Ready", "status": "True", "observedGeneration": gen}},
	}
}

// The API checks resourceVersion and UID, applies the JSON merge patch
// as sent and advances generation only when the spec changes.
type writerAPI struct {
	t              *testing.T
	doc            *cluster.Cluster
	lease          fluxTerm
	source, target writerObject
	mark           string
	denied         string
	attempts       []string
	conflicts      int
}

func writerFixture(t *testing.T) *writerAPI {
	t.Helper()
	doc := fluxCluster()
	doc.Metadata.UID = "uid-lab"
	doc.Metadata.Generation = 1
	doc.Spec.FluxSyncTransfer = &cluster.FluxSyncTransfer{ID: handoffID, SourceUID: "source", SyncUID: "target", Machines: map[string]string{"node-a": "uid-a"}}
	doc.Status.FluxSyncTransfer = cluster.FluxSyncTransferStatus{ApprovedID: handoffID, ActiveID: handoffID}
	f := &writerAPI{t: t, doc: doc, lease: fluxTerm{Holder: "a", LeaseUID: "lease", Transitions: 1, PodUID: "pod-a"}, mark: "flux",
		source: syncSource("main"), target: syncTarget(true)}
	for name, o := range map[string]writerObject{"source": f.source, "target": f.target} {
		meta := o.metadata()
		meta["uid"] = name
		meta["generation"] = 1
		meta["annotations"] = map[string]any{"example.com/keep": "yes"}
		meta["finalizers"] = []string{"finalizers.fluxcd.io"}
	}
	f.source.ready("main@sha1:000")
	f.target.spec()["timeout"] = "5m"
	f.target["status"] = map[string]any{"inventory": map[string]any{"entries": []map[string]any{{"id": "default_hello_apps_Deployment"}}}}
	return f
}

func (f *writerAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if path == f.denied {
		http.Error(w, "refused with sensitive text", http.StatusForbidden)
		return
	}
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	var obj *writerObject
	switch path {
	case clusterPath("lab"):
		write(f.doc)
		return
	case fluxNamespacePath:
		write(map[string]any{"metadata": map[string]any{"annotations": map[string]string{"liken.sh/feature": f.mark}}})
		return
	case leasesPath + "/" + leaseName:
		write(map[string]any{"metadata": map[string]string{"uid": f.lease.LeaseUID},
			"spec": map[string]any{"holderIdentity": f.lease.Holder, "leaseTransitions": f.lease.Transitions}})
		return
	case sourceURL, sourceObjects:
		obj = &f.source
	case targetURL, syncObjects:
		obj = &f.target
	default:
		f.t.Errorf("unexpected path %s", path)
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodGet {
		if *obj == nil {
			http.NotFound(w, r)
			return
		}
		write(*obj)
		return
	}
	f.attempts = append(f.attempts, r.Method+" "+path)
	data, _ := io.ReadAll(r.Body)
	var request writerObject
	if err := json.Unmarshal(data, &request); err != nil {
		f.t.Error(err)
		http.Error(w, "invalid", 400)
		return
	}
	switch r.Method {
	case http.MethodPost:
		if path != sourceObjects && path != syncObjects || request.metadata()["name"] != "flux-system" || request.metadata()["namespace"] != "flux-system" {
			f.t.Errorf("unexpected create %s %s", path, data)
		}
		if *obj != nil {
			f.conflicts++
			http.Error(w, "exists", http.StatusConflict)
			return
		}
		*obj = request
		request.metadata()["generation"] = 1
		request.metadata()["uid"] = "new-" + path
	case http.MethodPatch:
		if *obj == nil {
			http.NotFound(w, r)
			return
		}
		if request.metadata()["uid"] == nil || request.metadata()["resourceVersion"] == nil {
			f.t.Errorf("unconditional patch %s %s", path, data)
		}
		old := *obj
		if request.metadata()["uid"] != old.metadata()["uid"] || request.metadata()["resourceVersion"] != old.metadata()["resourceVersion"] {
			f.conflicts++
			http.Error(w, "conflict", http.StatusConflict)
			return
		}
		if r.Header.Get("Content-Type") != "application/merge-patch+json" {
			f.t.Errorf("unexpected patch content type %q", r.Header.Get("Content-Type"))
		}
		current, _ := json.Marshal(*obj)
		merged, err := jsonpatch.MergePatch(current, data)
		if err != nil {
			f.t.Error(err)
			http.Error(w, "invalid", 400)
			return
		}
		var updated writerObject
		if err := json.Unmarshal(merged, &updated); err != nil {
			f.t.Error(err)
			http.Error(w, "invalid", 400)
			return
		}
		if !reflect.DeepEqual(updated.spec(), old.spec()) {
			updated.metadata()["generation"] = updated.metadata()["generation"].(float64) + 1
		}
		*obj = updated
	default:
		f.t.Errorf("unexpected %s to %s", r.Method, path)
		http.Error(w, "unexpected", 500)
		return
	}
	obj.metadata()["resourceVersion"] = fmt.Sprint(10 + len(f.attempts))
	write(*obj)
}

func (f *writerAPI) reader() *fleetReader { return &fleetReader{client: testClient(f.t, f)} }
func (f *writerAPI) step(r *fleetReader) *api.Condition {
	f.t.Helper()
	result := r.writeFluxSync(f.doc, f.lease)
	if result == nil || result.Type != "FluxSyncReady" {
		f.t.Fatalf("missing FluxSyncReady, got %+v", result)
	}
	return result
}
func (f *writerAPI) settle(r *fleetReader) {
	f.t.Helper()
	var got *api.Condition
	for range 8 {
		got = f.step(r)
		if got.Status == api.ConditionTrue {
			f.doc.Status.FluxSyncTransfer.AdoptedID = handoffID
			return
		}
	}
	f.t.Fatalf("failed to reach matching pair, got %+v after %v", got, f.attempts)
}

func TestTheFluxWriterStampsBothObjectsInPlace(t *testing.T) {
	f := writerFixture(t)
	r := f.reader()
	if err := checkFluxAdoption(r.client, f.doc); err != nil {
		t.Fatal(err)
	}
	f.settle(r)
	f.settle(r)
	if len(f.attempts) != 2 {
		t.Fatalf("got %v, want one patch per object", f.attempts)
	}
	for _, o := range []writerObject{f.source, f.target} {
		if o.annotations()[transferKey] != handoffID || o.annotations()[termKey] == nil || o.annotations()["example.com/keep"] != "yes" ||
			len(o.metadata()["finalizers"].([]any)) != 1 || o["status"] == nil {
			t.Fatalf("bad stamp or loss of unrelated fields: %+v", o)
		}
	}
	if f.target.metadata()["uid"] != "target" || f.source.metadata()["uid"] != "source" || f.target.spec()["timeout"] != "5m" {
		t.Fatal("adoption replaced a UID or unrelated field")
	}
	old := f.source.annotations()[termKey]
	f.lease = fluxTerm{Holder: "b", LeaseUID: "lease", Transitions: 2, PodUID: "pod-b"}
	f.settle(r)
	if len(f.attempts) != 4 || f.source.annotations()[termKey] == old || f.source.annotations()[termKey] != f.target.annotations()[termKey] {
		t.Errorf("successor did not stamp both objects: %v", f.attempts)
	}
}

func TestTheFluxWriterRejectsUnconfirmedAdoption(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*writerAPI)
	}{
		{"source missing", func(f *writerAPI) { f.source = nil }},
		{"sync missing", func(f *writerAPI) { f.target = nil }},
		{"source replacement", func(f *writerAPI) { f.source.metadata()["uid"] = "new" }},
		{"sync replacement", func(f *writerAPI) { f.target.metadata()["uid"] = "new" }},
		{"source drift", func(f *writerAPI) { f.source.spec()["url"] = "https://elsewhere.example" }},
		{"sync drift", func(f *writerAPI) { f.target.spec()["prune"] = false }},
		{"namespace unmarked", func(f *writerAPI) { f.mark = "" }},
		{"namespace denied", func(f *writerAPI) { f.denied = fluxNamespacePath }},
		{"terminating", func(f *writerAPI) { f.source.metadata()["deletionTimestamp"] = "2026-10-10T00:00:00Z" }},
		{"foreign source", func(f *writerAPI) {
			f.source.metadata()["labels"] = map[string]string{"kustomize.toolkit.fluxcd.io/name": "someone"}
		}},
		{"foreign sync", func(f *writerAPI) {
			f.target.metadata()["labels"] = map[string]string{"kustomize.toolkit.fluxcd.io/namespace": "elsewhere"}
		}},
		{"self inventory", func(f *writerAPI) {
			f.target["status"] = map[string]any{"inventory": map[string]any{"entries": []map[string]any{{"id": "flux-system_flux-system_kustomize.toolkit.fluxcd.io_Kustomization"}}}}
		}},
		{"source inventory", func(f *writerAPI) {
			f.target["status"] = map[string]any{"inventory": map[string]any{"entries": []map[string]any{{"id": "flux-system_flux-system_source.toolkit.fluxcd.io_GitRepository"}}}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := writerFixture(t)
			tc.change(f)
			r := f.reader()
			if err := checkFluxAdoption(r.client, f.doc); err == nil {
				t.Error("approved transfer")
			}
			got := f.step(r)
			if got.Status != api.ConditionFalse || len(f.attempts) != 0 || strings.Contains(got.Message, "sensitive") {
				t.Errorf("unsafe adoption %+v, %v", got, f.attempts)
			}
		})
	}
}
