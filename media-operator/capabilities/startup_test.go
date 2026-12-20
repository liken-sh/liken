package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

func podEnvironment(t *testing.T) map[string]string {
	t.Helper()
	t.Setenv("NODE_NAME", "node-1")
	t.Setenv("POD_NAMESPACE", "media")
	t.Setenv("POD_NAME", "caps")
	env, err := downwardEnv(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	return env
}

func TestAgentRequiresACluster(t *testing.T) {
	podEnvironment(t)
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	var out, diagnostic bytes.Buffer
	if code := run(nil, &out, &diagnostic); code != 1 || out.Len() != 0 || !strings.Contains(diagnostic.String(), "KUBERNETES_SERVICE_HOST") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, &out, &diagnostic)
	}
}

// Start with no devices. A new GPU can appear after the agent reads
// its claim, while the pod continues to hold the original allocation.
func watchGPUs(t *testing.T) (dynamic.Interface, chan<- *ResourceSlice) {
	t.Helper()
	events := make(chan *ResourceSlice, 1)
	server := apiservertest.Start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if r.URL.Path != resourceSlicesPath || query.Get("fieldSelector") != "metadata.name=node-1-liken.sh" {
			t.Errorf("unexpected watch request %s", r.URL)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if query.Get("watch") != "true" {
			fmt.Fprintln(w, `{"apiVersion":"resource.k8s.io/v1","kind":"ResourceSliceList","metadata":{"resourceVersion":"1"},"items":[]}`)
			return
		}
		if query.Get("sendInitialEvents") == "true" {
			fmt.Fprintln(w, `{"type":"BOOKMARK","object":{"apiVersion":"resource.k8s.io/v1","kind":"ResourceSlice","metadata":{"resourceVersion":"1","annotations":{"k8s.io/initial-events-end":"true"}}}}`)
		}
		w.(http.Flusher).Flush()
		event := "ADDED"
		for {
			select {
			case <-r.Context().Done():
				return
			case slice := <-events:
				if err := json.NewEncoder(w).Encode(map[string]any{"type": event, "object": slice}); err != nil {
					t.Error(err)
					return
				}
				w.(http.Flusher).Flush()
				event = "MODIFIED"
			}
		}
	}))
	watcher, err := dynamic.NewForConfig(server.Config())
	if err != nil {
		t.Fatal(err)
	}
	return watcher, events
}

func publishGPUs(t *testing.T, events chan<- *ResourceSlice, version string, gpus ...SliceDevice) {
	t.Helper()
	slice := likenSlice(gpus...)
	slice.APIVersion, slice.Kind = "resource.k8s.io/v1", "ResourceSlice"
	slice.Metadata = ResourceSliceMeta{Name: "node-1-liken.sh", ResourceVersion: version}
	select {
	case events <- slice:
	default:
		t.Fatal("the watch did not consume the previous slice")
	}
	synctest.Wait()
}

const agentPodPath = "/api/v1/namespaces/media/pods/caps"

func startGPUAgent(t *testing.T, env map[string]string) (*fakeAPI, chan<- *ResourceSlice) {
	t.Helper()
	api, client := startAPI(t)
	api.put(t, "/api/v1/nodes/node-1", map[string]any{
		"metadata": map[string]string{"name": "node-1", "uid": "node-uid"},
	})
	api.put(t, agentPodPath, map[string]any{
		"status": map[string]any{"resourceClaimStatuses": []map[string]string{
			{"name": claimName, "resourceClaimName": "allocated"},
		}},
	})
	api.put(t, "/apis/resource.k8s.io/v1/namespaces/media/resourceclaims/allocated", map[string]any{
		"status": map[string]any{"allocation": map[string]any{"devices": map[string]any{
			"results": []map[string]string{{"driver": likenDriver, "device": "onboard"}},
		}}},
	})
	watcher, events := watchGPUs(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	done := make(chan error, 1)
	go func() { done <- startAgent(ctx, client, watcher, env, servesUntilTheEnd) }()
	t.Cleanup(func() {
		cancel()
		synctest.Wait()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("agent shutdown: %v", err)
			}
		default:
			t.Error("agent did not stop with the watch")
		}
	})
	synctest.Wait()
	return api, events
}

func TestAgentFollowsRenderNodesUntilTheClaimNeedsReplacing(t *testing.T) {
	env := podEnvironment(t)
	fakeSysfs(t, "0000:00:02.0")
	synctest.Test(t, func(t *testing.T) {
		api, events := startGPUAgent(t, env)
		if got := api.writesTo(""); got != 0 {
			t.Fatalf("agent wrote %d times with no slice", got)
		}
		gpu := gpuDevice("onboard", "0000:00:02.0")
		delete(gpu.Attributes, "vendor")
		publishGPUs(t, events, "2", gpu)
		slice, found := get[ResourceSlice](t, api, mediaSlicePath)
		if !found || len(slice.Spec.Devices) != 1 || slice.Spec.Devices[0].Name != "onboard" {
			t.Fatalf("expected a device for the held GPU, got %+v", slice)
		}
		attrs := slice.Spec.Devices[0].Attributes
		if v := attrs["decodeH264"].Bool; v == nil || *v || attrs["vendor"].String != nil {
			t.Fatalf("expected no decoder or vendor for the removed render node, got %+v", attrs)
		}

		publishGPUs(t, events, "3", gpu, gpuDevice("extra", "0000:03:00.0"))
		if got := api.writesTo("DELETE " + agentPodPath); got != 1 {
			t.Fatalf("pod deletions = %d, want 1", got)
		}
	})
}

func TestAgentStopsBeforeRegistrationIfNodeIsMissing(t *testing.T) {
	_, client := startAPI(t)
	watcher, _ := watchGPUs(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	err := startAgent(ctx, client, watcher, podEnvironment(t), servesUntilTheEnd)
	if err == nil || !strings.Contains(err.Error(), "reading Node node-1") {
		t.Fatalf("agent startup returned %v", err)
	}
}
