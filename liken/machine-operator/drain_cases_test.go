package main

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/liken/kubernetes"
)

func TestNewDrainAfterHumanCordon(t *testing.T) {
	fake := &drainAPI{pods: []kubernetes.Pod{pod("web", "default")}}
	c := testClient(t, fake.handler())
	node := drainNode(true, false, drainNow.Add(-drainDeadline).Format(time.RFC3339))
	finishDrain(c, node, nil, machineEvents{}, nil)
	if strings.Contains(fake.patched, "unschedulable") || !strings.Contains(fake.patched, `"liken.sh/draining-since":null`) {
		t.Fatalf("cleanup patch %s, want only the drain timestamp removed", fake.patched)
	}
	delete(node.Metadata.Annotations, drainingSinceAnnotation)
	conv := gateThroughDrain(&reader{client: c}, node, rebootingConvergence(), drainNow, machineEvents{}, nil)
	if conv.requestReboot || len(fake.evictions) != 1 {
		t.Errorf("new drain requested reboot=%v with evictions %v", conv.requestReboot, fake.evictions)
	}
}

func TestDrainEvictsAPodThatArrivesAtCordon(t *testing.T) {
	fake := &drainAPI{}
	h := fake.handler()
	c := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch {
			fake.pods = []kubernetes.Pod{pod("web", "default")}
		}
		h.ServeHTTP(w, r)
	}))
	conv := gateThroughDrain(&reader{client: c}, drainNode(false, false, ""),
		rebootingConvergence(), drainNow, machineEvents{}, &passOutcome{})
	if conv.requestReboot || len(fake.evictions) != 1 {
		t.Errorf("allowed reboot with a newly bound pod and %d evictions", len(fake.evictions))
	}
}
