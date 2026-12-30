package main

import (
	"net/http"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/bluetooth-operator/bonds"
	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

type slicePasses struct {
	publish *publisher
	api     *slicePublishFixture
	adapter adapterAddressReader
	paired  map[string]controller
}

func bluetoothSlicePasses(t *testing.T, adapter adapterAddressReader, paired map[string]controller) *slicePasses {
	t.Helper()
	cdiTempDir(t)
	sysfsFor(t)
	api := &slicePublishFixture{}
	server := apiservertest.Start(t, api.handler(t))
	publish := &publisher{
		client:   apiclient.New(apiservertest.Host, server.Client(), ""),
		nodeName: "liken-1",
		owner:    testOwner(),
		relays:   relaysFor(t),
		failures: newFailures(),
	}
	f := &slicePasses{publish: publish, api: api, adapter: adapter, paired: paired}
	f.pass(t)
	if api.created != nil {
		api.existing = api.created
		api.existing.Metadata.ResourceVersion = "7"
		// The API server fills in timeAdded for stored taints.
		for _, device := range api.existing.Spec.Devices {
			for i := range device.Taints {
				device.Taints[i].TimeAdded = "2026-10-01T12:00:00Z"
			}
		}
		api.created = nil
	}
	t.Logf("initial requests %v", api.requests)
	api.requests = nil
	return f
}

func (f *slicePasses) pass(t *testing.T) {
	t.Helper()
	if !f.publish.reconcile(pairedSet(f.paired), f.adapter, nil) {
		t.Error("the Bluetooth publisher requested a retry, want a successful pass")
	}
}

func (f *slicePasses) follow(t *testing.T, scripts ...[]string) *watchServer {
	t.Helper()
	initial := "[]"
	if f.api.existing != nil {
		initial = encode(t, []*ResourceSlice{f.api.existing})
	}
	stream := newWatchServer(ResourceSlicesPath, "ResourceSliceList", []string{initial}, scripts...)
	stream.apiVersion = "resource.k8s.io/v1"
	handler := stream.handler(t)
	watcher := testWatcher(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("fieldSelector"); got != "metadata.name=liken-1-bluetooth.liken.sh" {
			t.Errorf("slice selector %q, want only this node's Bluetooth slice", got)
		}
		handler.ServeHTTP(w, r)
	}))
	requests := make(chan struct{}, 1)
	f.publish.watchSlice(t.Context(), watcher, func() {
		select {
		case requests <- struct{}{}:
		default:
		}
	})
	woken, attaches := wakes(t.Context(), nil, nil, requests, nil, nil)
	settled := settle(t.Context(), woken, settleWindow, settleLimit)
	done := make(chan error, 1)
	go func() {
		done <- loop(t.Context(), settled, attaches, nil, func() { f.pass(t) }, f.publish.attach)
	}()
	t.Cleanup(func() {
		select {
		case err := <-done:
			if err != errShutdown {
				t.Errorf("Bluetooth loop returned %v, want shutdown", err)
			}
		case <-time.After(time.Second):
			t.Error("the Bluetooth loop did not stop")
		}
	})
	settleSlice()
	if stream.opened() == 0 {
		t.Fatal("the Bluetooth operator did not watch its slice")
	}
	_, requestsSent := stream.openWatches()
	t.Logf("watch startup requests: %d collection, %d direct", len(requestsSent), len(f.api.requests))
	f.api.requests = nil
	return stream
}

func settleSlice() {
	synctest.Wait()
	time.Sleep(settleWindow)
	synctest.Wait()
}

func noRadioAddress() (bonds.Address, error) { return bonds.Address{}, ErrNoAdapter }

func TestUnchangedBluetoothSlicePasses(t *testing.T) {
	for _, c := range []struct {
		name    string
		adapter adapterAddressReader
		paired  map[string]controller
	}{
		{"media bus", adapterIs(t), nil},
		{"sleeping controller", adapterIs(t), map[string]controller{testMAC: {Name: "Player One"}}},
		{"absent slice", noRadioAddress, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := bluetoothSlicePasses(t, c.adapter, c.paired)
				f.follow(t)
				for range 60 {
					f.pass(t)
				}
				t.Logf("60 unchanged passes sent %d direct requests", len(f.api.requests))
				if len(f.api.requests) != 0 {
					t.Errorf("first request %q, want no direct requests", f.api.requests[0])
				}
			})
		})
	}
}

func TestBluetoothRestoresAnEditedSlice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := bluetoothSlicePasses(t, adapterIs(t), nil)
		edited := *f.api.existing
		edited.Metadata.ResourceVersion = "8"
		edited.Spec.Devices = nil
		event := encode(t, map[string]any{"type": "MODIFIED", "object": edited})
		stream := f.follow(t, []string{pause, event, holdOpen})
		f.api.existing = &edited
		stream.release()
		settleSlice()

		deviceNamed(t, f.api.updated, testBus)
		if got := f.api.updated.Metadata.ResourceVersion; got != "8" {
			t.Errorf("repair replaced version %q, want 8", got)
		}
	})
}

func TestBluetoothRecreatesADeletedSlice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := bluetoothSlicePasses(t, adapterIs(t), nil)
		event := encode(t, map[string]any{"type": "DELETED", "object": f.api.existing})
		stream := f.follow(t, []string{pause, event, holdOpen})
		f.api.existing = nil
		stream.release()
		settleSlice()

		deviceNamed(t, f.api.created, testBus)
	})
}

func TestBluetoothChecksTheSliceBeforeAcknowledgingUnpair(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := bluetoothSlicePasses(t, adapterIs(t), nil)
		f.follow(t)
		// The watch still shows only the bus. The API server also
		// lists the controller that this pass must remove.
		f.api.existing.Metadata.ResourceVersion = "8"
		f.api.existing.Spec.Devices = append(f.api.existing.Spec.Devices, publishedDevice())
		if !f.publish.reconcile(pairedSet(connectedController()), f.adapter, map[string]bool{testMAC: true}) {
			t.Fatal("the Bluetooth publisher did not acknowledge the removal")
		}

		deviceNamed(t, f.api.updated, testBus)
		if got := f.api.updated; got.Metadata.ResourceVersion != "8" || !slices.Equal(sliceNames(got), []string{testBus}) {
			t.Errorf("after unpair the slice lists %v at version %q, want only %s replacing version 8", sliceNames(got), got.Metadata.ResourceVersion, testBus)
		}
	})
}
