package main

import (
	"io"
	"net/http"
	"testing"
	"testing/synctest"

	"k8s.io/client-go/kubernetes"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// noVolumes is an API server without a PersistentVolume.
func noVolumes(w http.ResponseWriter, request *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if request.URL.Query().Get("watch") != "true" {
		_, _ = io.WriteString(w, `{"kind":"PersistentVolumeList","apiVersion":"v1","metadata":{"resourceVersion":"1"},"items":[]}`)
		return
	}
	if request.URL.Query().Get("sendInitialEvents") == "true" {
		_, _ = io.WriteString(w, `{"type":"BOOKMARK","object":{"kind":"PersistentVolume","apiVersion":"v1",`+
			`"metadata":{"resourceVersion":"1","annotations":{"k8s.io/initial-events-end":"true"}}}}`+"\n")
	}
	_ = http.NewResponseController(w).Flush()
	<-request.Context().Done()
}

// Until the first list, the node neither pulls on demand nor reclaims a work
// tree.
func TestARefusedWatchIsLoggedOnceAndTheDriverGoesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := apiservertest.Start(t, http.HandlerFunc(noVolumes))
		refusal := server.Refuse("persistentvolumes")
		client, err := kubernetes.NewForConfig(server.Config())
		if err != nil {
			t.Fatalf("building the client: %v", err)
		}
		ctx, log := apiservertest.CaptureLog(t)
		n, _ := testNode(t, io.Discard)
		demands := newDemandWatch(n, client, n.logger)
		go demands.run(ctx)
		refusal.Outlast(t, log, demands.listed.Load)
	})
}
