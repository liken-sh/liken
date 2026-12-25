package main

import (
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func audioSlicePasses(t *testing.T) (*reconciler, *slicePublishFixture) {
	t.Helper()
	api := &slicePublishFixture{}
	r := testReconciler(t, api, staticGraph(outputGraph(map[pcmAddress]string{})), "pcmC0D0p")
	outputs, err := readEndpoints()
	if err != nil {
		t.Fatal(err)
	}
	r.cardRead = func() ([]alsaEndpoint, error) { return outputs, nil }
	if err := r.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	if api.created == nil {
		t.Fatal("the first pass created no slice")
	}
	api.existing = api.created
	api.created = nil
	api.existing.Metadata.ResourceVersion = "7"
	// The API server defaults timeAdded even though the card supplied no time.
	api.existing.Spec.Devices[0].Taints[0].TimeAdded = "2026-10-01T12:00:00Z"
	t.Logf("initial requests %v", api.requests)
	api.requests = nil
	return r, api
}

func followAudioSlice(t *testing.T, r *reconciler, current *ResourceSlice, scripts ...[]string) *watchServer {
	t.Helper()
	stream := newWatchServer(ResourceSlicesPath, "resource.k8s.io/v1", "ResourceSlice",
		[]string{encode(t, []*ResourceSlice{current})}, scripts...)
	r.readings = newMetrics("test")
	wakes := make(chan struct{}, 1)
	r.requestPass = func() {
		select {
		case wakes <- struct{}{}:
		default:
		}
	}
	r.watchSlice(t.Context(), testWatcher(t, serveCollections(t, nil, stream)))
	settled := settle(t.Context(), wakes, settleWindow, settleLimit)
	done := make(chan error, 1)
	go func() { done <- run(t.Context(), r, settled) }()
	t.Cleanup(func() {
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(testTimeout):
			t.Error("the audio loop did not stop")
		}
	})
	synctest.Wait()
	time.Sleep(settleWindow)
	synctest.Wait()
	queries := stream.requests()
	if len(queries) == 0 {
		t.Fatal("the audio operator did not watch its slice")
	}
	for _, query := range queries {
		values, err := url.ParseQuery(query)
		if err != nil {
			t.Fatal(err)
		}
		if got := values.Get("fieldSelector"); got != "metadata.name=liken-1-audio.liken.sh" {
			t.Errorf("slice selector %q, want only this node's audio slice", got)
		}
	}
	return stream
}

func TestUnchangedAudioSlicePasses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, api := audioSlicePasses(t)
		stream := followAudioSlice(t, r, api.existing)
		t.Logf("watch startup sent %d collection requests and %d direct requests", len(stream.requests()), len(api.requests))
		api.requests = nil
		for range 60 {
			if err := r.pass(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		t.Logf("60 unchanged passes sent %d direct requests", len(api.requests))
		if len(api.requests) != 0 {
			t.Errorf("first direct request %q, want none", api.requests[0])
		}
	})
}

func TestAudioRestoresAnEditedSlice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, api := audioSlicePasses(t)
		edited := *api.existing
		edited.Metadata.ResourceVersion = "8"
		edited.Spec.Devices = nil
		event := encode(t, map[string]any{"type": "MODIFIED", "object": edited})
		stream := followAudioSlice(t, r, api.existing, []string{pause, event, holdOpen})
		api.existing = &edited
		stream.release()
		time.Sleep(settleWindow)
		synctest.Wait()
		if api.updated == nil || len(api.updated.Spec.Devices) != 1 || api.updated.Metadata.ResourceVersion != "8" {
			t.Errorf("the operator sent %+v after the edit, want one device replacing version 8", api.updated)
		}
	})
}

func TestAudioRecreatesADeletedSlice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, api := audioSlicePasses(t)
		event := encode(t, map[string]any{"type": "DELETED", "object": api.existing})
		stream := followAudioSlice(t, r, api.existing, []string{pause, event, holdOpen})
		api.existing = nil
		stream.release()
		time.Sleep(settleWindow)
		synctest.Wait()
		if api.created == nil || len(api.created.Spec.Devices) != 1 {
			t.Errorf("the operator sent %+v after deletion, want a slice with one device", api.created)
		}
	})
}

func TestAudioReportsASliceWatchRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, api := audioSlicePasses(t)
		followAudioSlice(t, r, api.existing, []string{})
		time.Sleep(time.Minute)
		synctest.Wait()
		if !strings.Contains(scrape(t, r.readings), `audio_watch_restarts_total{kind="ResourceSlice"} 1`) {
			t.Error("the reopened ResourceSlice watch did not count one restart")
		}
	})
}

func TestAudioChecksTheSliceBeforeTheFinalTaint(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, api := audioSlicePasses(t)
		followAudioSlice(t, r, api.existing)
		api.requests = nil
		api.existing = publishedSlice(testDevices(), 3)
		api.existing.Metadata.ResourceVersion = "9"
		r.taintEverything(t.Context())
		if api.updated == nil || api.updated.Metadata.ResourceVersion != "9" {
			t.Errorf("the final taint sent %v, want to replace version 9", api.requests)
		}
	})
}
