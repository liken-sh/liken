package main

import (
	"context"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"
)

// fakeDynamic returns a fake dynamic client that can list Adapters,
// Peripherals, and PairingRequests.
func fakeDynamic(objects ...runtime.Object) *dynamicfake.FakeDynamicClient {
	return dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{
			pairingRequestGVR: "PairingRequestList",
			peripheralGVR:     "PeripheralList",
			adapterGVR:        "AdapterList",
		}, objects...)
}

// syncBuffer is a writer that pairFlow's goroutine writes while the test
// reads it.
type syncBuffer struct {
	mu      sync.Mutex
	builder strings.Builder
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.builder.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.builder.String()
}

func adapterObject(name string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": driverGroup + "/" + driverVersion,
		"kind":       "Adapter",
		"metadata":   map[string]any{"name": name},
	}}
}

func TestSoleAdapter(t *testing.T) {
	client := fakeDynamic(adapterObject("04-4a-69-66-92-27"))
	name, err := soleAdapter(context.Background(), client)
	if err != nil {
		t.Fatalf("soleAdapter returned an error: %v", err)
	}
	if name != "04-4a-69-66-92-27" {
		t.Fatalf("soleAdapter = %q, want 04-4a-69-66-92-27", name)
	}
}

func TestSoleAdapterRefusesWhenNotExactlyOne(t *testing.T) {
	for _, client := range []dynamic.Interface{
		fakeDynamic(),
		fakeDynamic(adapterObject("one"), adapterObject("two")),
	} {
		if _, err := soleAdapter(context.Background(), client); err == nil {
			t.Fatal("soleAdapter returned no error, want one when the cluster has 0 or 2 Adapters")
		}
	}
}

// theRequest returns the only PairingRequest in namespace, the one that
// pairFlow created.
func theRequest(t *testing.T, client dynamic.Interface, namespace string) *unstructured.Unstructured {
	t.Helper()
	list, err := client.Resource(pairingRequestGVR).Namespace(namespace).List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("listing requests: %v", err)
	}
	if len(list.Items) != 1 {
		t.Fatalf("the namespace has %d PairingRequests, want 1", len(list.Items))
	}
	return &list.Items[0]
}

// setStatus writes a request's status as the operator would, which
// sends pairFlow a watch event.
func setStatus(t *testing.T, client dynamic.Interface, namespace string, request *unstructured.Unstructured, status map[string]any) {
	t.Helper()
	request = request.DeepCopy()
	if err := unstructured.SetNestedMap(request.Object, status, "status"); err != nil {
		t.Fatalf("setting status: %v", err)
	}
	if _, err := client.Resource(pairingRequestGVR).Namespace(namespace).Update(context.Background(), request, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("updating the request: %v", err)
	}
}

func wantOutput(t *testing.T, out *syncBuffer, want string) {
	t.Helper()
	synctest.Wait()
	if !strings.Contains(out.String(), want) {
		t.Fatalf("pairing output = %q, want it to contain %q", out.String(), want)
	}
}

func wantDevice(t *testing.T, client dynamic.Interface, namespace, want string) {
	t.Helper()
	synctest.Wait()
	request := theRequest(t, client, namespace)
	if got, _, _ := unstructured.NestedString(request.Object, "spec", "device"); got != want {
		t.Fatalf("selected device = %q, want %q", got, want)
	}
}

func TestPairFlowApprovesAPickedDevice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const namespace = "liken-system"
		client := fakeDynamic()
		selections := make(chan string, 1)
		watching := make(chan struct{})
		out := &syncBuffer{}

		type result struct {
			peripheral string
			err        error
		}
		done := make(chan result, 1)
		go func() {
			peripheral, err := pairFlow(t.Context(), client,
				pairOptions{Namespace: namespace, Adapter: "04-4a-69-66-92-27", Window: 180},
				selections, out, watching)
			done <- result{peripheral, err}
		}()

		<-watching
		request := theRequest(t, client, namespace)

		setStatus(t, client, namespace, request, map[string]any{
			"phase": phaseOpen,
			"seen": []any{
				map[string]any{"address": "A0:AB:51:33:B7:12", "name": "DualSense"},
			},
		})
		wantOutput(t, out, "A0:AB:51:33:B7:12")

		selections <- "1"
		wantDevice(t, client, namespace, "A0:AB:51:33:B7:12")

		setStatus(t, client, namespace, theRequest(t, client, namespace), map[string]any{
			"phase":      phasePaired,
			"peripheral": "a0-ab-51-33-b7-12",
		})

		got := <-done
		if got.err != nil {
			t.Fatalf("pairFlow returned an error: %v", got.err)
		}
		if got.peripheral != "a0-ab-51-33-b7-12" {
			t.Fatalf("peripheral = %q, want a0-ab-51-33-b7-12", got.peripheral)
		}
	})
}

func TestReadSelections(t *testing.T) {
	selections := make(chan string, 2)
	readSelections(context.Background(), strings.NewReader("1\ntwo\n"), selections)
	if got := <-selections; got != "1" {
		t.Fatalf("first line = %q, want 1", got)
	}
	if got := <-selections; got != "two" {
		t.Fatalf("second line = %q, want two", got)
	}
}

func TestRequestName(t *testing.T) {
	name := requestName()
	if !strings.HasPrefix(name, "pair-") {
		t.Fatalf("requestName = %q, want a pair- prefix", name)
	}
	if name == requestName() {
		t.Fatal("two calls of requestName returned the same name, want different names")
	}
}

func TestPairFlowRejectsABadSelectionAndKeepsGoing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const namespace = "liken-system"
		client := fakeDynamic()
		selections := make(chan string)
		watching := make(chan struct{})
		out := &syncBuffer{}

		done := make(chan string, 1)
		go func() {
			peripheral, _ := pairFlow(t.Context(), client,
				pairOptions{Namespace: namespace, Adapter: "04-4a-69-66-92-27"},
				selections, out, watching)
			done <- peripheral
		}()

		<-watching
		request := theRequest(t, client, namespace)
		setStatus(t, client, namespace, request, map[string]any{
			"phase": phaseOpen,
			"seen":  []any{map[string]any{"address": "A0:AB:51:33:B7:12", "name": "DualSense"}},
		})
		wantOutput(t, out, "A0:AB:51:33:B7:12")

		selections <- "9"
		wantOutput(t, out, "no device 9")

		selections <- "1"
		wantDevice(t, client, namespace, "A0:AB:51:33:B7:12")

		setStatus(t, client, namespace, theRequest(t, client, namespace), map[string]any{
			"phase":      phasePaired,
			"peripheral": "a0-ab-51-33-b7-12",
		})
		if got := <-done; got != "a0-ab-51-33-b7-12" {
			t.Fatalf("peripheral = %q, want a0-ab-51-33-b7-12", got)
		}
	})
}

func TestPairFlowReportsAnExpiredWindow(t *testing.T) {
	const namespace = "liken-system"
	client := fakeDynamic()
	watching := make(chan struct{})

	done := make(chan error, 1)
	go func() {
		_, err := pairFlow(context.Background(), client,
			pairOptions{Namespace: namespace, Adapter: "04-4a-69-66-92-27"},
			make(chan string), &syncBuffer{}, watching)
		done <- err
	}()

	<-watching
	setStatus(t, client, namespace, theRequest(t, client, namespace), map[string]any{"phase": phaseExpired})

	if err := <-done; err == nil {
		t.Fatal("pairFlow returned no error after the request expired, want one")
	}
}

func TestPairFlowCancelClosesTheWindow(t *testing.T) {
	const namespace = "liken-system"
	client := fakeDynamic()
	watching := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan error, 1)
	go func() {
		_, err := pairFlow(ctx, client,
			pairOptions{Namespace: namespace, Adapter: "04-4a-69-66-92-27"},
			make(chan string), &syncBuffer{}, watching)
		done <- err
	}()

	<-watching
	cancel()

	if err := <-done; err == nil {
		t.Fatal("pairFlow returned no error after its context was cancelled, want one")
	}

	list, err := client.Resource(pairingRequestGVR).Namespace(namespace).List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 0 {
		t.Errorf("after cancellation %d requests remain, want none", len(list.Items))
	}
}

func TestPairFlowWatchesItsRequestFromTheCreate(t *testing.T) {
	const namespace = "liken-system"
	client := fakeDynamic()
	client.PrependReactor("create", "pairingrequests", func(action k8stesting.Action) (bool, runtime.Object, error) {
		created := action.(k8stesting.CreateAction).GetObject().(*unstructured.Unstructured)
		created.SetResourceVersion("41")
		return false, nil, nil
	})
	var restrictions k8stesting.WatchRestrictions
	client.PrependWatchReactor("pairingrequests", func(action k8stesting.Action) (bool, watch.Interface, error) {
		restrictions = action.(k8stesting.WatchAction).GetWatchRestrictions()
		return false, nil, nil
	})
	watching := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan error, 1)
	go func() {
		_, err := pairFlow(ctx, client,
			pairOptions{Namespace: namespace, Adapter: "04-4a-69-66-92-27"},
			make(chan string), &syncBuffer{}, watching)
		done <- err
	}()
	<-watching
	cancel()
	<-done

	if restrictions.ResourceVersion != "41" {
		t.Errorf("the watch opened from version %q, want the create's 41", restrictions.ResourceVersion)
	}
	if name, ok := restrictions.Fields.RequiresExactMatch("metadata.name"); !ok || !strings.HasPrefix(name, "pair-") {
		t.Errorf("the watch selected %q, want metadata.name of the request, which starts with pair-", restrictions.Fields)
	}
}
