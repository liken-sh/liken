package main

import (
	"testing"
	"testing/synctest"
	"time"
)

// A pod loses its place only when its node is known to be gone for good. A node
// that restarts is back within the grace.
func TestOnlyANodeThatIsLongGoneLosesItsPods(t *testing.T) {
	node := func(status string, since time.Duration) *Node {
		one := notReadyNode("node-2", since)
		one.Status.Conditions[0].Status = status
		return one
	}
	cases := []struct {
		name  string
		node  func() *Node
		stays bool
	}{
		{name: "one that has not answered for a while", node: func() *Node { return node("Unknown", 11*time.Minute) }},
		{name: "one that says it is not ready", node: func() *Node { return node("False", 11*time.Minute) }},
		{name: "one that restarts", node: func() *Node { return node("Unknown", 9*time.Minute) }, stays: true},
		{name: "one that is ready", node: func() *Node { return node("True", 11*time.Minute) }, stays: true},
		{name: "one with no verdict", node: func() *Node { return &Node{Metadata: ObjectMeta{Name: "node-2"}} }, stays: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cluster := newFakeCluster()
				reporter := readyReporter(seedCatalog(cluster, "house", "house"))
				reporter.Spec.NodeName, reporter.Metadata.UID = "node-2", "the-first"
				cluster.pods[reporter.Metadata.Name] = reporter
				cluster.nodes["node-2"] = c.node()

				reportingOperator(t, cluster).pass()

				pod := cluster.heldPod("house-reporter")
				if stays := pod != nil && pod.Metadata.UID == "the-first"; stays != c.stays {
					t.Errorf("the first pod stays: %v, want %v", stays, c.stays)
				}
			})
		})
	}
}
