package main

// The switch of a namespace between Plaintext and MutualTLS (plan 104).
// An agent in MutualTLS refuses a plaintext peer and a plaintext agent
// cannot reach it, so the operator moves a namespace in three steps, and
// only a durable copy ever runs Permissive, which accepts both:
//
//  1. Each durable copy moves to Permissive, one at a time, through plan
//     103's rollout (copyevictions.go).
//  2. Each screen is replaced in the new mode, and each new Job starts in
//     it. A running Job finishes in its own mode, which a permissive copy
//     still accepts.
//  3. When no member runs the old mode, each durable copy moves to the
//     new mode, through the same rollout.
//
// The step is derived from the labels of the running members on every
// pass, so a restart of the operator continues a switch where it was. A
// member with no label comes from an older operator, which ran only
// plaintext.

import (
	"fmt"
	"slices"
	"strings"
)

// gossipPlan is what the pass builds in one namespace: the mode of a
// durable copy, the mode of every other pod with an agent, and the mode
// the Catalog's status shows.
type gossipPlan struct {
	target gossipMode
	copies gossipMode
	others gossipMode
	status gossipMode
	// step is 0 when the namespace runs the target mode everywhere, and
	// 1, 2, or 3 during a switch.
	step int
	// left names the members that still run another mode than the one
	// the step moves them to, in name order.
	left []string
	// tlsMembers is true when a running member is in a mode with TLS.
	tlsMembers bool
}

// podGossipMode is the mode a pod runs, from its label.
func podGossipMode(pod *Pod) gossipMode {
	switch mode := gossipMode(pod.Metadata.Labels[gossipModeLabelKey]); mode {
	case gossipPermissive, gossipMutualTLS:
		return mode
	}
	return gossipPlaintext
}

// isDurableCopy reports whether the pod is a durable copy of a store.
// Only the copies carry the store label.
func isDurableCopy(pod *Pod) bool {
	return pod.Metadata.Labels[storeLabelKey] != ""
}

// planGossip derives the plan from the target mode and the namespace's
// members. A member that has ended runs no agent, so it does not count.
func planGossip(target gossipMode, members []Pod) gossipPlan {
	old := gossipPlaintext
	if target == gossipPlaintext {
		old = gossipMutualTLS
	}
	var running []*Pod
	for index := range members {
		if phase := members[index].Status.Phase; phase == podSucceeded || phase == podFailed {
			continue
		}
		running = append(running, &members[index])
	}
	oldCopies, oldOthers := false, false
	modes := map[gossipMode]bool{}
	for _, pod := range running {
		mode := podGossipMode(pod)
		modes[mode] = true
		if mode != old {
			continue
		}
		if isDurableCopy(pod) {
			oldCopies = true
		} else {
			oldOthers = true
		}
	}
	plan := gossipPlan{target: target, copies: target, others: target}
	switch {
	case oldCopies:
		plan.step, plan.copies, plan.others = 1, gossipPermissive, old
	case oldOthers:
		plan.step, plan.copies = 2, gossipPermissive
	case modes[gossipPermissive]:
		plan.step = 3
	}
	plan.status = statusMode(target, modes)
	plan.tlsMembers = modes[gossipPermissive] || modes[gossipMutualTLS]
	for _, pod := range running {
		want := plan.others
		if isDurableCopy(pod) {
			want = plan.copies
		}
		if plan.step != 0 && podGossipMode(pod) != want {
			plan.left = append(plan.left, pod.Metadata.Name)
		}
	}
	slices.Sort(plan.left)
	return plan
}

// jobMembers are the unfinished Jobs that run an agent, each as a member
// with the labels of its pod template. A Job between two pods runs no
// pod, and its next pod starts in its template's mode, so the Job holds
// the switch until it finishes. Each such Job has an
// activeDeadlineSeconds, so it holds the switch no longer than that. A
// suspended Job starts no pod until a person resumes it, so it does not
// hold the switch.
func jobMembers(jobs []Job) []Pod {
	var members []Pod
	for index := range jobs {
		job := &jobs[index]
		suspended := job.Spec.Suspend != nil && *job.Spec.Suspend
		if job.finished() || suspended || !runsAgent(&job.Spec.Template.Spec) {
			continue
		}
		members = append(members, Pod{Metadata: ObjectMeta{
			Namespace: job.Metadata.Namespace, Name: "Job " + job.Metadata.Name,
			Labels: job.Spec.Template.Metadata.Labels,
		}})
	}
	return members
}

// statusMode is the mode the Catalog shows: the one mode every member
// runs, or Permissive while they differ. A namespace with no members
// shows its target.
func statusMode(target gossipMode, modes map[gossipMode]bool) gossipMode {
	switch {
	case len(modes) == 0:
		return target
	case len(modes) > 1 || modes[gossipPermissive]:
		return gossipPermissive
	case modes[gossipMutualTLS]:
		return gossipMutualTLS
	}
	return gossipPlaintext
}

// describe is the message of the condition while the namespace switches:
// the step, the direction, and the members left.
func (p gossipPlan) describe() string {
	steps := map[int]string{
		1: "each durable copy moves to Permissive",
		2: "each screen and each Job moves to " + string(p.target),
		3: "each durable copy moves to " + string(p.target),
	}
	message := fmt.Sprintf("switching to %s, step %d of 3: %s", p.target, p.step, steps[p.step])
	if len(p.left) > 0 {
		message += "; waiting on " + strings.Join(p.left, ", ")
	}
	return message
}
