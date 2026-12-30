package main

import (
	"io"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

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

// Until the first list, the driver deletes no copy.
func TestARefusedWatchIsLoggedOnceAndTheDriverGoesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := apiservertest.Start(t, http.HandlerFunc(noVolumes))
		refusal := server.Refuse("persistentvolumes")
		client, err := kubernetes.NewForConfig(server.Config())
		if err != nil {
			t.Fatalf("building the client: %v", err)
		}
		ctx, log := apiservertest.CaptureLog(t)
		d := testDriver(t)
		runAPod(t, d, "some-cache")
		go newSweeper(d.node, client, time.Hour, quietLogger()).run(ctx)
		refusal.Outlast(t, log, func() bool { return len(copiesIn(t, d)) == 0 })
	})
}
