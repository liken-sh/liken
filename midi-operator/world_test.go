package main

// The environment that the tests run the operator in: a fake API server,
// and one or two machines with a fake router each. Both parts of the
// operator run together, so a test declares what a person would and
// looks at what the router does. A test runs in a synctest bubble.

import (
	"context"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/events"
)

const (
	stage = "stage"
	booth = "booth"

	keysSelector  = `device.attributes["midi.liken.sh"].vendor == "09e8"`
	synthSelector = `device.attributes["midi.liken.sh"].vendor == "1397"`

	keysPort  = "stage-usb-09e8-0049-3-9-port-1-source"
	synthPort = "stage-usb-1397-00d4-0123-port-1-destination"

	// The connection from card 1 to card 2, where the tests plug in the
	// keyboard and the synthesizer.
	keysToSynth = "20:0 24:0"
)

type world struct {
	api    *fakeAPI
	router *fakeRouter
	// driver answers the kubelet of the machine whose node started last.
	driver *driver
	// report gets the log lines of the programs.
	report func(line string)
}

// newWorld returns a cluster with the machine stage, which has the
// keyboard as card 1 and the synthesizer as card 2.
func newWorld(t *testing.T) *world {
	w := &world{api: startFakeAPI(t), router: newFakeRouter(t), report: func(line string) { t.Log(line) }}
	w.setReady(stage, true)
	// The matcher reads its own image from its pod.
	w.api.put(podsIn, "midi-operator-0", corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "midi-operator-0", Namespace: "studio"},
		Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "operator", Image: "midi-operator:1"}}},
	})
	w.router.plug(t, 1, "3-9", keyboard)
	w.router.plug(t, 2, "3-10", synthesizer)
	return w
}

func (w *world) setReady(machine string, ready bool) {
	status := corev1.ConditionFalse
	if ready {
		status = corev1.ConditionTrue
	}
	w.api.put(nodesPath, machine, corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: machine},
		Status:     corev1.NodeStatus{Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: status}}},
	})
}

// declare creates a MidiConnection, or changes its spec.
func (w *world) declare(name, from, to string) {
	w.api.put(connectionsPath, name, midiConnection{
		Metadata: metadata{Name: name},
		Spec:     midiConnectionSpec{From: connectionEnd{from}, To: connectionEnd{to}},
	})
}

// start runs part of the operator until the function that it returns is
// called, or until the test ends.
func (w *world) start(t *testing.T, run func(context.Context, *apiclient.Client, dynamic.Interface)) (stop func()) {
	t.Helper()
	client := apiclient.New(apiservertest.Host, w.api.server.Client(), "")
	watcher, err := dynamic.NewForConfig(w.api.server.Config())
	if err != nil {
		t.Fatalf("building the dynamic client: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		run(ctx, client.WithContext(ctx), watcher)
	}()
	stop = func() {
		cancel()
		<-done
	}
	t.Cleanup(stop)
	settle()
	return stop
}

func (w *world) startMatcher(t *testing.T) (stop func()) {
	return w.start(t, func(ctx context.Context, client *apiclient.Client, watcher dynamic.Interface) {
		recorder := events.New(ctx, client, component, events.Options{Instance: "midi-operator-0", Log: io.Discard})
		newMatcher(client, recorder, "midi-operator-0", "studio", w.report).run(ctx, watcher)
	})
}

func (w *world) startNode(t *testing.T, machine string, r *fakeRouter) (stop func()) {
	return w.start(t, func(ctx context.Context, client *apiclient.Client, watcher dynamic.Interface) {
		n, err := newNode(client, r, machine, r.sysfs, r.cdi(), w.report)
		if err != nil {
			t.Errorf("starting the node: %v", err)
			return
		}
		n.reset = func(cable) error { return nil }
		w.driver = &driver{node: n}
		if err := n.run(ctx, watcher); err != nil {
			t.Errorf("the node returned %v", err)
		}
	})
}

// playing returns a world where the keyboard plays the synthesizer.
func playing(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.declare("keys-to-synth", keysSelector, synthSelector)
	w.startMatcher(t)
	w.startNode(t, stage, w.router)
	settle()
	w.router.take()
	w.expectConnected(t, keysToSynth)
	return w
}

// settle advances the fake clock by more than the matcher's quiet time
// and less than any retry, and waits until the operator is idle.
func settle() {
	time.Sleep(4 * matcherQuiet)
	synctest.Wait()
}

func expectSame(t *testing.T, what string, got, want []string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%s: %q, want %q", what, got, want)
	}
}

func (w *world) expectConnected(t *testing.T, want ...string) {
	t.Helper()
	expectSame(t, "the router's connections", w.router.connected(), want)
}

func (w *world) expectDone(t *testing.T, want ...string) {
	t.Helper()
	expectSame(t, "what the operator did", w.router.take(), want)
}

func (w *world) connection(t *testing.T, name string) midiConnection {
	t.Helper()
	return stored[midiConnection](t, w.api, connectionsPath, name)
}

// expectCondition checks the condition Connected, and that its message
// contains each of the words.
func (w *world) expectCondition(t *testing.T, name string, status conditions.Status, reason string, words ...string) {
	t.Helper()
	got, found := conditions.Find(w.connection(t, name).Status.Conditions, conditionConnected)
	if !found || got.Status != status || got.Reason != reason {
		t.Errorf("Connected is %q with the reason %q, want %s with %s. The message is %q", got.Status, got.Reason, status, reason, got.Message)
	}
	for _, word := range words {
		if !strings.Contains(got.Message, word) {
			t.Errorf("the message is %q, want it to contain %q", got.Message, word)
		}
	}
}
