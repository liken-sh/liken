package main

import (
	"encoding/json"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/kubernetes/fakeapi"
)

func TestTheMachineWatchKeepsTheNewVersionAfterAnAnnotationEdit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := newPassAPI()
		client, watcher := passClients(t, server)
		var wakes atomic.Int32
		r := watchThisMachine(t.Context(), watcher, client, "node-1", "lab", func() { wakes.Add(1) }, func(string) {})
		awaitCopies(t, r)
		wakes.Store(0)

		edited := fakeapi.Object("liken.sh/v1alpha1", "Machine", "", "node-1", nil)
		edited["metadata"].(map[string]any)["annotations"] = map[string]string{"example.org/note": "ready"}
		body, _ := json.Marshal(edited)
		if err := client.RequestJSON(http.MethodPut, kubernetes.MachinesPath+"/node-1", body, nil); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		server.Forget()
		current, err := r.machine("node-1")
		if err != nil {
			t.Fatal(err)
		}
		if current.Metadata.Annotations["example.org/note"] != "ready" || current.Metadata.ResourceVersion != server.ResourceVersion(kubernetes.MachinesPath, "node-1") {
			t.Fatalf("the watch kept stale Machine metadata %+v", current.Metadata)
		}
		if got := server.Requests(); len(got) != 0 {
			t.Errorf("reading the updated Machine sent %v", got)
		}
		if got := wakes.Load(); got != 0 {
			t.Errorf("an annotation edit started %d passes, want none", got)
		}
	})
}
