package main

import (
	"slices"

	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

// A copy with a damaged file that the agent cannot keep waits for a person, for days
// if nobody looks. Its keeper is not ready all the while, and takes the one
// disruption that the budget allows. Then no other node with a keeper could be
// drained, and one full disk would hold up the update of a whole cluster. So another
// node gets a keeper in its place, and the budget does not count the one that waits.
//
// That is a node which spec.durable.nodeSelector matches, as for each keeper that
// moves. When the copy is well, the number of keepers is as before, and the ReplicaSet
// chooses which one goes: one that is not ready first, and then the one that became
// ready last. The new copy stays, because the labels alone say which nodes have a
// durable copy.

// stuck lists the nodes with such a copy.
func stuck(copies []sqlite.DatabaseCopy) (nodes []string) {
	for _, c := range copies {
		if c.DeletionTimestamp == nil && c.WaitsForPerson() {
			nodes = append(nodes, c.Spec.Node)
		}
	}
	slices.Sort(nodes)
	return nodes
}

// keepersOn counts the keepers on these nodes that are not ready.
func keepersOn(nodes []string, keepers []core.Pod) (count int32) {
	for _, pod := range keepers {
		if slices.Contains(nodes, pod.Spec.NodeName) && !podReady(pod) {
			count++
		}
	}
	return count
}

// unavailable is the number of keepers that the budget lets go. The one that waits
// can become ready while the operator is down, and then this is one too many. So
// the number always leaves a ready keeper, of those that the Deployment has now.
func (p keeperPlan) unavailable(replicas int32) int32 {
	if p.stuck == 0 {
		return 1
	}
	return max(1, min(1+p.stuck, min(p.count, replicas)-1))
}

// written has the last numbers that the operator wrote for a Database. Its watch can
// be older than that, and an old number must not let one keeper too many go.
type written struct{ replicas, unavailable int32 }

// replicas is the smaller number of the watch and of the last write. So a smaller
// budget comes before fewer keepers, and a larger one after more keepers.
func (o *operator) replicas(current *apps.Deployment) int32 {
	if current == nil {
		return 0
	}
	seen := *current.Spec.Replicas
	if last := o.written[meta.GetControllerOf(current).UID].replicas; last > 0 {
		return min(seen, last)
	}
	return seen
}

func (o *operator) wrote(uid types.UID, change func(*written)) {
	if o.written == nil {
		o.written = map[types.UID]written{}
	}
	last := o.written[uid]
	change(&last)
	o.written[uid] = last
}
