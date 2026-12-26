package main

// strandedpods.go deletes the reporter and the recorder from a node that is
// gone. A pod that the operator makes itself stays on a lost node, because the
// API server waits for the kubelet to confirm its delete. The same pass then
// creates the pod again, where the scheduler can place it.

import (
	"context"
	"fmt"
	"os"
	"time"
)

// How long a node stays NotReady before its pods are deleted. Ten
// minutes clears a liken machine's upgrade reboot.
const strandedNodeGrace = 10 * time.Minute

// The node condition this file reads, and the verdict that means the
// kubelet is answering.
const (
	nodeConditionReady = "Ready"
	nodeReadyVerdict   = "True"
)

// A node, as this operator reads it: the name a pod's nodeName carries,
// and the conditions the Ready verdict is one of.
type Node struct {
	Metadata ObjectMeta `json:"metadata"`
	Status   NodeStatus `json:"status"`
}

type NodeStatus struct {
	Conditions []NodeCondition `json:"conditions,omitempty"`
}

// The fields this operator reads of a node condition. The status is a
// string, because a condition has three states. The transition time is
// the clock the grace is measured on, so no pass keeps a timer.
type NodeCondition struct {
	Type               string    `json:"type"`
	Status             string    `json:"status"`
	LastTransitionTime time.Time `json:"lastTransitionTime,omitzero"`
}

type NodeList struct {
	Metadata ListMeta `json:"metadata"`
	Items    []Node   `json:"items"`
}

// Nodes are cluster-scoped, so the path carries no namespace.
const nodesPath = "/api/v1/nodes"

// deleteStrandedPods deletes the pods of one Catalog that are on a node that
// has been NotReady past the grace. The delete is forced, because the kubelet
// that would confirm a graceful one is the thing that is gone.
func (o *operator) deleteStrandedPods(ctx context.Context, catalog *NamespaceCatalog, stranded map[string]bool) {
	if o.reads == nil {
		return
	}
	namespace, name := catalog.Metadata.Namespace, catalog.Metadata.Name
	for _, podName := range []string{reporterPodName(name), recorderPodName(name)} {
		pod := o.reads.pods[libraryKey(namespace, podName)]
		if pod == nil || !stranded[pod.Spec.NodeName] {
			continue
		}
		deleted, err := ForceDeletePod(ctx, o.client, namespace, podName, pod.Metadata.UID)
		if err != nil {
			fmt.Fprintf(os.Stderr, "deleting the stranded pod %s/%s: %v\n", namespace, podName, err)
		}
		if err != nil || !deleted {
			continue
		}
		o.forgetPod(namespace, podName)
		message := fmt.Sprintf("Deleted the pod %s, because its node %s has not been Ready for more than %s",
			podName, pod.Spec.NodeName, strandedNodeGrace)
		o.logf("catalog %s/%s: %s", namespace, name, message)
		o.recorder.Warning(catalogReference(catalog), reasonStrandedPodDeleted, message)
	}
}

// The nodes whose Ready condition has said anything but True for longer
// than the grace. A node with no Ready condition, or one with no
// transition time, is not one of them: a verdict with no time is no
// verdict.
func strandedNodes(nodes []Node, now time.Time) map[string]bool {
	stranded := map[string]bool{}
	for index := range nodes {
		node := &nodes[index]
		if notReadyPastGrace(node, now) {
			stranded[node.Metadata.Name] = true
		}
	}
	return stranded
}

func notReadyPastGrace(node *Node, now time.Time) bool {
	for _, condition := range node.Status.Conditions {
		if condition.Type != nodeConditionReady || condition.Status == nodeReadyVerdict {
			continue
		}
		return !condition.LastTransitionTime.IsZero() &&
			now.Sub(condition.LastTransitionTime) > strandedNodeGrace
	}
	return false
}
