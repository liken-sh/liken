package main

// A pod that the scheduler placed and whose container doesn't start. The
// kubelet keeps trying without an end, so such a pod never fails, and
// neither does its Job.

import (
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
)

// startLimit is how long a container can take to start before the operator
// reports it. The kubelet gives no reason in the pod's status when it can't
// mount a volume or prepare a device. It waits up to two minutes for a
// volume before it posts an Event, so a shorter limit would send people to
// a pod without one.
const startLimit = 2 * time.Minute

// startingReasons has the reasons that a container has while it starts
// normally.
var startingReasons = map[string]bool{"": true, "ContainerCreating": true, "PodInitializing": true}

// cantStart returns why the container of a pending pod doesn't start, or
// nil while it can still start by itself.
func (o *operator) cantStart(p *pod) *waiting {
	status := recorderStatus(p)
	if status.State.Running != nil {
		return nil
	}
	placed := time.Time{}
	for _, c := range p.Status.Conditions {
		if c.Type == corev1.PodScheduled && c.Status == corev1.ConditionTrue {
			placed = c.LastTransitionTime.Time
		}
	}
	if hold := status.State.Waiting; hold != nil && !startingReasons[hold.Reason] {
		return &waiting{reasonContainerWaiting, fmt.Sprintf("The container of the pod %s can't start: %s: %s", p.Name, hold.Reason, hold.Message)}
	}
	if placed.IsZero() {
		return nil
	}
	if due := placed.Add(startLimit); time.Now().Before(due) {
		o.wakeAt(due)
		return nil
	}
	return &waiting{reasonContainerWaiting, fmt.Sprintf("The container of the pod %s hasn't started since the scheduler placed the pod at %s. The events of the pod can say why",
		p.Name, placed.UTC().Format(time.RFC3339))}
}
