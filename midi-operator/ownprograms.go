package main

// The programs that claim a port with a pod of somebody's own. When the
// container of one ends and starts again, the pod keeps its claim and the
// router sees nothing. So each node watches the pods of its machine, and ends
// the notes that such a container leaves on. For a Sequencer, the matcher
// counts the restarts.

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/tools/cache"

	"github.com/liken-sh/liken/kubernetes/endedpods"
	"github.com/liken-sh/liken/kubernetes/informer"
)

// claims reports whether a pod has any ResourceClaim.
func claims(pod *unstructured.Unstructured) bool {
	named, _, _ := unstructured.NestedFieldNoCopy(pod.Object, "spec", "resourceClaims")
	list, _ := named.([]any)
	return len(list) > 0
}

// withoutPlainPods keeps only the metadata of a pod without a claim, so that
// the store doesn't grow with the machine's other work.
func withoutPlainPods(pod *unstructured.Unstructured) {
	if !claims(pod) {
		delete(pod.Object, "spec")
		delete(pod.Object, "status")
	}
}

func claimantHandler(signal func()) cache.ResourceEventHandler {
	return cache.FilteringResourceEventHandler{
		FilterFunc: func(object any) bool {
			pod, found := object.(*unstructured.Unstructured)
			return !found || claims(pod)
		},
		Handler: markHandler(signal, endingsMark),
	}
}

// endingsMark changes when a container ends, or when the pod learns the name of
// its claim.
func endingsMark(p corev1.Pod) string {
	mark := fmt.Sprintf("%s %s", p.UID, p.Status.Phase)
	for _, each := range p.Status.ResourceClaimStatuses {
		if each.ResourceClaimName != nil {
			mark += " " + *each.ResourceClaimName
		}
	}
	for _, each := range containerStatuses(&p) {
		mark += fmt.Sprintf(" %s=%d", each.Name, endingsOf(each))
	}
	return mark
}

func containerStatuses(p *corev1.Pod) []corev1.ContainerStatus {
	return slices.Concat(p.Status.InitContainerStatuses, p.Status.ContainerStatuses)
}

// claimOf returns the name of the ResourceClaim that a pod has under a name
// of its own.
func claimOf(p *corev1.Pod, name string) string {
	for _, each := range p.Spec.ResourceClaims {
		if each.Name == name && each.ResourceClaimName != nil {
			return *each.ResourceClaimName
		}
	}
	for _, each := range p.Status.ResourceClaimStatuses {
		if each.Name == name && each.ResourceClaimName != nil {
			return *each.ResourceClaimName
		}
	}
	return ""
}

// player returns the only container that can play on the cable of a hold. It
// returns false when there are several, in one pod or in some that share the
// claim, because nothing says which one played. An init container that is done
// counts only when nothing else can play.
func (h hold) player(pods []corev1.Pod) (player corev1.ContainerStatus, only bool) {
	request, _, _ := strings.Cut(h.Request, "/")
	var players, done []corev1.ContainerStatus
	for _, p := range pods {
		if p.Namespace != h.Claim.Namespace || endedpods.Ended(string(p.Status.Phase)) {
			continue
		}
		for index, container := range slices.Concat(p.Spec.InitContainers, p.Spec.Containers) {
			if !slices.ContainsFunc(container.Resources.Claims, func(named corev1.ResourceClaim) bool {
				chosen, _, _ := strings.Cut(named.Request, "/")
				return claimOf(&p, named.Name) == h.Claim.Name && (chosen == "" || chosen == request)
			}) {
				continue
			}
			var status corev1.ContainerStatus
			for _, each := range containerStatuses(&p) {
				if each.Name == container.Name {
					status = each
				}
			}
			if index < len(p.Spec.InitContainers) && isDone(container, status) {
				done = append(done, status)
			} else {
				players = append(players, status)
			}
		}
	}
	if len(players) == 0 {
		players = done
	}
	if len(players) != 1 {
		return corev1.ContainerStatus{}, false
	}
	return players[0], true
}

// isDone reports whether an init container ended well. The kubelet starts a
// sidecar again.
func isDone(container corev1.Container, status corev1.ContainerStatus) bool {
	sidecar := container.RestartPolicy != nil && *container.RestartPolicy == corev1.ContainerRestartPolicyAlways
	return !sidecar && status.State.Terminated != nil && status.State.Terminated.ExitCode == 0
}

// claimants returns the pods of this machine that have a claim.
func (n *node) claimants() []corev1.Pod {
	var pods []corev1.Pod
	for _, object := range n.pods.View().Store.List() {
		if pod, found := object.(*unstructured.Unstructured); !found || !claims(pod) {
			continue
		}
		pod, err := informer.Convert[corev1.Pod](object)
		if err != nil {
			informer.Report("the cached pods", err)
			continue
		}
		pods = append(pods, pod)
	}
	return pods
}

// endOfCrashed ends the notes of each program of somebody's own whose container
// ended since the last pass. The caller holds mu.
func (n *node) endOfCrashed(current map[link]bool) error {
	var pods []corev1.Pod
	var problems []error
	for claim, holds := range n.holds {
		if slices.ContainsFunc(holds, func(h hold) bool { return h.Sequencer != "" }) {
			continue
		}
		// The driver can still read what prepare returned.
		holds, changed := slices.Clone(holds), false
		for index, h := range holds {
			// A clock that falls silent is noticed by its ticks.
			if h.Port.Status.Direction != destination || h.Port.Status.ofProgram() {
				continue
			}
			if pods == nil {
				pods = n.claimants()
			}
			player, only := h.player(pods)
			count := endingsOf(player)
			if !only || h.ContainerRestarts != nil && *h.ContainerRestarts == count {
				continue
			}
			for l := range current {
				if l.from == h.Cable.end() && h.ContainerRestarts != nil && count > *h.ContainerRestarts {
					n.ring(l.to, endingOf(h.Port.Status))
				}
			}
			holds[index].ContainerRestarts, changed = &count, true
		}
		if changed {
			n.holds[claim] = holds
			if err := writeHolds(n.cdi, claim, holds); err != nil {
				problems = append(problems, fmt.Errorf("writing the CDI file: %w", err))
			}
		}
	}
	return errors.Join(problems...)
}
