package main

import (
	"fmt"
	"slices"
	"strings"

	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/klog/v2"

	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

type keeperPlan struct {
	copies, count int32
	selector      meta.LabelSelector
	id            string
	// durable has every node of the cluster, and whether the selector matches
	// it. The agents use the same rule for a durable copy, so a taint does
	// not count here.
	durable map[string]bool
	// stuck is the number of keepers of copies that wait for a person. See
	// sparekeeper.go.
	stuck int32
	waits []string // the nodes of these copies
}

// placement finds the nodes for the keepers. A node that has one counts even
// when it takes no new pod, so that a taint for a repair does not lower the
// number of keepers.
func placement(d *sqlite.Database, nodes []core.Node, keepers []core.Pod, waits []string) (keeperPlan, error) {
	p := keeperPlan{copies: d.Spec.Durable.Copies, durable: map[string]bool{}}
	if p.copies == 0 {
		p.copies = 2
	}
	if d.Spec.Durable.NodeSelector != nil {
		p.selector = *d.Spec.Durable.NodeSelector
	}
	selector, err := meta.LabelSelectorAsSelector(&p.selector)
	if err != nil {
		return p, fmt.Errorf("reading spec.durable.nodeSelector: %w", err)
	}
	for _, n := range nodes {
		p.durable[n.Name] = selector.Matches(labels.Set(n.Labels))
		has := slices.ContainsFunc(keepers, func(pod core.Pod) bool { return pod.Spec.NodeName == n.Name })
		if p.durable[n.Name] && (has || accepts(n, d.Spec.Durable.Tolerations)) {
			p.count++
		}
	}
	p.stuck, p.waits = keepersOn(waits, keepers), waits
	p.count = min(p.count, p.copies+p.stuck)
	p.id = placementID(d.UID, selector.String())
	return p, nil
}

// accepts reports whether the taints of a node let a keeper start there.
// Kubernetes itself puts the taints of its own prefix on a node that is
// cordoned, away, or short of something. They come and go, and a drain must
// not lower the number of keepers.
func accepts(n core.Node, tolerations []core.Toleration) bool {
	return !slices.ContainsFunc(n.Spec.Taints, func(taint core.Taint) bool {
		if taint.Effect == core.TaintEffectPreferNoSchedule || strings.HasPrefix(taint.Key, "node.kubernetes.io/") {
			return false
		}
		return !slices.ContainsFunc(tolerations, func(t core.Toleration) bool {
			return t.ToleratesTaint(klog.Background(), &taint, false)
		})
	})
}

// ready counts the nodes with a ready keeper and a durable copy. During a
// move two keepers can be on one node.
func (p keeperPlan) ready(keepers []core.Pod) (nodes []string) {
	for _, pod := range keepers {
		if podReady(pod) && p.durable[pod.Spec.NodeName] {
			nodes = append(nodes, pod.Spec.NodeName)
		}
	}
	slices.Sort(nodes)
	return slices.Compact(nodes)
}

// misplaced are the keepers on nodes that lost their label. The scheduler
// looks at the labels only when it places a pod.
func (p keeperPlan) misplaced(keepers []core.Pod) (pods []core.Pod) {
	for _, pod := range keepers {
		durable, exists := p.durable[pod.Spec.NodeName]
		if exists && !durable && pod.Labels[placementLabel] == p.id {
			pods = append(pods, pod)
		}
	}
	return pods
}
