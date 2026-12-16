package main

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/resourceslice"
)

const testDisplaySlice = "liken-1-display.liken.sh"

type displaySliceLoop struct {
	store    *objectStore
	readings *metrics
	devices  []SliceDevice
	publish  func()

	mu       sync.Mutex
	requests []string
	passes   int
}

func (l *displaySliceLoop) countRequest(method string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.requests = append(l.requests, method)
}

func (l *displaySliceLoop) drain() ([]string, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	requests, passes := l.requests, l.passes
	l.requests, l.passes = nil, 0
	return requests, passes
}

func runDisplaySliceLoop(t *testing.T) *displaySliceLoop {
	t.Helper()
	loop := &displaySliceLoop{
		store:    newObjectStore(t, resourceslice.Path, "resource.k8s.io/v1", "ResourceSlice"),
		readings: newMetrics(componentName, "dev"),
		devices:  sliceDevices(testOutputs(t)),
	}
	client := loop.store.client().WithRequestCounter(loop.countRequest)
	stored := sliceDevices(testOutputs(t))
	// The server defaults timeAdded, but the connector has no such value.
	stored[0].Taints[0].TimeAdded = "2026-10-01T12:00:00Z"
	if err := EnsureResourceSlice(nil, client, "liken-1", testOwner(), stored); err != nil {
		t.Fatal(err)
	}
	initial, _ := loop.drain()
	t.Logf("initial requests %v", initial)

	retries := make(chan struct{}, 1)
	requestPass := func() {
		select {
		case retries <- struct{}{}:
		default:
		}
	}
	loop.publish = slicePublisher(t.Context(), loop.store.watcher(), "liken-1", requestPass, loop.readings, func(watch *resourceslice.Watch) {
		loop.mu.Lock()
		loop.passes++
		loop.mu.Unlock()
		if err := EnsureResourceSlice(watch, client, "liken-1", testOwner(), loop.devices); err != nil {
			t.Error(err)
		}
	})
	go runOutputLoop(t.Context(), outputEvents{retries: retries}, outputEvents{}, loop.publish, func() {})
	settleDisplaySlice()
	queries := loop.store.asked()
	if len(queries) == 0 {
		t.Fatal("the display operator did not watch its slice")
	}
	for _, query := range queries {
		if got := query.Get("fieldSelector"); got != "metadata.name="+testDisplaySlice {
			t.Errorf("slice selector %q, want only this node's display slice", got)
		}
	}
	startup, _ := loop.drain()
	t.Logf("watch startup sent %d collection request(s), direct requests %v", len(queries), startup)
	return loop
}

func settleDisplaySlice() {
	synctest.Wait()
	time.Sleep(settleWindow)
	synctest.Wait()
}

func TestUnchangedDisplaySlicePasses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		loop := runDisplaySliceLoop(t)
		for range 60 {
			loop.publish()
		}
		requests, passes := loop.drain()
		t.Logf("%d unchanged publication passes sent %d direct requests", passes, len(requests))
		if len(requests) != 0 || passes != 60 {
			t.Errorf("want no requests for 60 unchanged passes, got %v for %d passes", requests, passes)
		}
	})
}

func (l *displaySliceLoop) checkRepair(t *testing.T, method string, generation int64) {
	t.Helper()
	settleDisplaySlice()
	// Give the watch another window to report the operator's own write.
	settleDisplaySlice()
	requests, passes := l.drain()
	if !slices.Equal(requests, []string{method}) || passes != 1 {
		t.Errorf("got %v in %d passes, want one %s in one pass", requests, passes, method)
	}
	current, err := apiclient.Get[ResourceSlice](l.store.client(), resourceslice.Path+"/"+testDisplaySlice)
	if err != nil {
		t.Fatal(err)
	}
	if current.Spec.Pool.Generation != generation || !sameDevices(current.Spec.Devices, l.devices) {
		t.Errorf("generation %d with %v, want generation %d with all connectors", current.Spec.Pool.Generation, deviceNames(current.Spec.Devices), generation)
	}
}

func TestDisplayRepairsAnEditedSlice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		loop := runDisplaySliceLoop(t)
		edited := ResourceSlice{
			Metadata: ResourceSliceMeta{Name: testDisplaySlice},
			Spec:     ResourceSliceSpec{Pool: ResourcePool{Generation: 6}, Devices: loop.devices[1:]},
		}
		loop.store.put(edited)
		synctest.Wait()
		edited.Spec.Pool.Generation++
		edited.Spec.Devices = loop.devices[2:]
		loop.store.put(edited)
		loop.checkRepair(t, "PUT", 8)
	})
}

func TestDisplayRecreatesADeletedSlice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		loop := runDisplaySliceLoop(t)
		loop.store.remove(testDisplaySlice)
		loop.checkRepair(t, "POST", 1)
	})
}

func TestDisplayRepublishSharesTheSliceWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		loop := runDisplaySliceLoop(t)
		plugin := draPlugin{republish: loop.publish}
		go plugin.republishSlice()
		loop.publish()
		synctest.Wait()
		requests, passes := loop.drain()
		if passes != 2 || len(requests) != 0 {
			t.Errorf("got %v in %d passes, want two passes without a request", requests, passes)
		}
	})
}

func TestDisplayReportsASliceWatchRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		loop := runDisplaySliceLoop(t)
		loop.store.hangUp()
		time.Sleep(time.Minute)
		synctest.Wait()
		if !strings.Contains(scrape(t, loop.readings), `display_watch_restarts_total{kind="ResourceSlice"} 1`) {
			t.Error("the reopened ResourceSlice watch did not count one restart")
		}
	})
}
