package main

// A pod that doesn't start, because the scheduler can't place it or because the
// kubelet can't start its container. Both keep trying without an end, so such a
// pod never fails, and neither does its Job.

import (
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
)

// placeLimit is how long the scheduler can refuse a pod before the operator reports it.
// Two pods can need one claim, such as the ports of the Sequencers. While the claim of the
// first one gets its devices, the scheduler refuses the other one, and it also refuses a pod
// whose claim another pod has just given back. It tries again by itself after a second, and
// then after two. The pod's status is the same as for a claim that no machine can fulfil,
// so only the time tells them apart.
const placeLimit = 5 * time.Second

// unplaced returns the scheduler's message for a pod that it has refused for placeLimit, and
// an empty string for a pod that it can still place by itself.
func (o *operator) unplaced(p *pod) string {
	message := unscheduled(p)
	if message == "" {
		return ""
	}
	// The scheduler changes this time only when the status changes, and not at each try.
	since := later(p.CreationTimestamp.Time, podCondition(p, corev1.PodScheduled).LastTransitionTime.Time)
	if due := since.Add(placeLimit); time.Now().Before(due) {
		o.wakeAt(due)
		return ""
	}
	return message
}

// startLimit is how long a container can take to start before the operator
// reports it. The kubelet gives no reason in the pod's status when it can't
// mount a volume or prepare a device. It waits up to two minutes for a
// volume before it posts an Event, so a shorter limit would send people to
// a pod without one.
const startLimit = 2 * time.Minute

// startingReasons has the reasons that a container has while it starts
// normally.
var startingReasons = map[string]bool{"": true, "ContainerCreating": true, "PodInitializing": true}

// cantStart returns why a container of a pod doesn't start, or nil while
// it can still start by itself.
func (o *operator) cantStart(p *pod, status corev1.ContainerStatus) *waiting {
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
