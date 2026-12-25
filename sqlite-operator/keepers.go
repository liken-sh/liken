package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	policy "k8s.io/api/policy/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

const (
	keeperLabel    = sqlite.Group + "/database-uid"
	placementLabel = sqlite.Group + "/placement"
)

// A zero-surge rollout removes an old pod first. Give a new selector a
// separate Deployment so the old one can keep serving during the move. Two
// keepers of different placements can share a node, and its copy.
func placementID(uid types.UID, selector string) string {
	hash := sha256.Sum256([]byte(string(uid) + "\x00" + selector))
	return fmt.Sprintf("%x", hash[:12])
}

func keeperSelector(d *sqlite.Database) *meta.LabelSelector {
	return &meta.LabelSelector{MatchLabels: map[string]string{keeperLabel: string(d.UID)}}
}

func keepers(d *sqlite.Database, p keeperPlan, deployments []apps.Deployment) (*apps.Deployment, []apps.Deployment) {
	var current *apps.Deployment
	var old []apps.Deployment
	for _, dep := range deployments {
		if dep.Namespace != d.Namespace || !meta.IsControlledBy(&dep, d) || dep.DeletionTimestamp != nil {
			continue
		}
		if dep.Name == "sqlite-keeper-"+p.id {
			current = &dep
			continue
		}
		id := dep.Spec.Template.Labels[placementLabel]
		if id != "" && dep.Name == "sqlite-keeper-"+id && dep.Spec.Template.Labels[keeperLabel] == string(d.UID) {
			old = append(old, dep)
		}
	}
	return current, old
}

func (o *operator) ensureKeepers(d *sqlite.Database, p keeperPlan, current *apps.Deployment, old []apps.Deployment, running []core.Pod, available bool) error {
	want := keeperDeployment(d, p, o.image)
	path := "/apis/apps/v1/namespaces/" + d.Namespace + "/deployments"
	if current == nil {
		return o.writeChild(d, path, want.ObjectMeta, want, "KeeperDeployment")
	}
	misplaced := p.misplaced(running)
	if p.count > 0 && len(misplaced) > 0 {
		// The Deployment would choose which keeper to delete, and could take
		// the one that is in its right place. Move the others first.
		want.Spec.Replicas = new(max(p.count, *current.Spec.Replicas))
	}
	// A template change can evict a keeper outside the budget. Wait for
	// the agent rollout before starting another rollout on the same nodes.
	if !available && !equality.Semantic.DeepEqual(want.Spec.Template, current.Spec.Template) {
		want.Spec.Template = current.Spec.Template
	}
	if !equality.Semantic.DeepEqual(want.Spec, current.Spec) || current.Labels[keeperLabel] != string(d.UID) {
		want.ObjectMeta = repairMeta(current.ObjectMeta, d)
		o.wrote(d.UID, func(w *written) { w.replicas = *want.Spec.Replicas })
		if err := o.writeChild(d, path, want.ObjectMeta, want, "KeeperDeployment"); err != nil {
			return err
		}
		if p.stuck > 0 && *want.Spec.Replicas > *current.Spec.Replicas {
			o.recorder.Normal(reference(d), "SpareKeeperAdded",
				"Another node that spec.durable.nodeSelector matches gets a keeper, and with it a durable copy of the database that stays there. The copies on these nodes stay closed until a person acts: "+short(p.waits))
		}
		return nil
	}
	if err := o.evict(d, misplaced); err != nil {
		return err
	}
	// Deleting a Deployment bypasses eviction admission. Do not retire
	// the old placement from stale readiness or during an agent rollout.
	s := current.Status
	if !available || p.count < p.copies && !replaced(old, running, p) || s.ObservedGeneration < current.Generation ||
		s.UpdatedReplicas != p.count || s.ReadyReplicas != p.count ||
		s.AvailableReplicas != p.count || s.Replicas != p.count {
		return nil
	}
	for _, dep := range old {
		body, _ := json.Marshal(meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &dep.UID, ResourceVersion: &dep.ResourceVersion}})
		if err := o.client.RequestJSON("DELETE", path+"/"+dep.Name, body, nil); err != nil {
			return err
		}
		o.recorder.Normal(reference(d), "KeepersMoved", "Removed the previous keeper Deployment "+dep.Name)
	}
	return nil
}

// replaced reports whether every node of the previous keepers has a ready new
// one. With fewer nodes than copies, the previous keepers can have a copy
// that no new one has.
func replaced(old []apps.Deployment, running []core.Pod, p keeperPlan) bool {
	covered := map[string]bool{}
	for _, pod := range running {
		if pod.Labels[placementLabel] == p.id && podReady(pod) {
			covered[pod.Spec.NodeName] = true
		}
	}
	return !slices.ContainsFunc(running, func(pod core.Pod) bool {
		return pod.Labels[placementLabel] != p.id && pod.Spec.NodeName != "" && !covered[pod.Spec.NodeName] &&
			slices.ContainsFunc(old, func(dep apps.Deployment) bool { return dep.Name == "sqlite-keeper-"+pod.Labels[placementLabel] })
	})
}

// evict moves the keepers that are on a wrong node, through the budget. The
// Deployment makes a new pod, and the scheduler finds a node for it.
func (o *operator) evict(d *sqlite.Database, pods []core.Pod) error {
	budget, found := informer.Cached[policy.PodDisruptionBudget](o.budgets, d.Namespace+"/"+budgetName(d))
	if !found || budget.Status.ObservedGeneration < budget.Generation {
		return nil // The watch brings its status.
	}
	for _, pod := range pods[:min(len(pods), int(budget.Status.DisruptionsAllowed))] {
		body, err := json.Marshal(policy.Eviction{
			TypeMeta:      meta.TypeMeta{APIVersion: "policy/v1", Kind: "Eviction"},
			ObjectMeta:    meta.ObjectMeta{Name: pod.Name, Namespace: pod.Namespace},
			DeleteOptions: &meta.DeleteOptions{Preconditions: &meta.Preconditions{UID: &pod.UID}},
		})
		if err != nil {
			return err
		}
		err = o.client.RequestJSON("POST", "/api/v1/namespaces/"+pod.Namespace+"/pods/"+pod.Name+"/eviction", body, nil)
		if apiclient.Stale(err) || errors.Is(err, apiclient.ErrThrottled) {
			return nil // The pod or the budget changed, and the watch brings that.
		}
		if err != nil {
			return fmt.Errorf("evicting the keeper %s: %w", pod.Name, err)
		}
		o.recorder.Normal(reference(d), "KeeperEvicted",
			fmt.Sprintf("Evicted the keeper %s, because spec.durable.nodeSelector no longer matches the node %s", pod.Name, pod.Spec.NodeName))
	}
	return nil
}

func nodesOf(pods []core.Pod) (nodes []string) {
	for _, pod := range pods {
		nodes = append(nodes, pod.Spec.NodeName)
	}
	return nodes
}

func budgetName(d *sqlite.Database) string { return "sqlite-keeper-" + string(d.UID) }

func (o *operator) ensureBudget(d *sqlite.Database, unavailable int32) error {
	path := "/apis/policy/v1/namespaces/" + d.Namespace + "/poddisruptionbudgets"
	want := policy.PodDisruptionBudget{
		TypeMeta:   meta.TypeMeta{APIVersion: "policy/v1", Kind: "PodDisruptionBudget"},
		ObjectMeta: childMeta(d, budgetName(d)),
		// With two replicas one must remain healthy. With one the
		// budget allows zero. A permanent minimum of one would prevent
		// draining the only eligible node. EvictionSafe warns before it.
		// See sparekeeper.go for a larger number.
		Spec: policy.PodDisruptionBudgetSpec{
			Selector:                   keeperSelector(d),
			MaxUnavailable:             new(intstr.FromInt32(unavailable)),
			UnhealthyPodEvictionPolicy: new(policy.IfHealthyBudget),
		},
	}
	if got, found := informer.Cached[policy.PodDisruptionBudget](o.budgets, d.Namespace+"/"+want.Name); found {
		if !meta.IsControlledBy(got, d) {
			return fmt.Errorf("PodDisruptionBudget %s belongs to another owner", want.Name)
		}
		last := o.written[d.UID].unavailable
		if equality.Semantic.DeepEqual(got.Spec, want.Spec) && (last == 0 || last == unavailable) && got.Labels[keeperLabel] == string(d.UID) {
			return nil
		}
		want.ObjectMeta = repairMeta(got.ObjectMeta, d)
	}
	o.wrote(d.UID, func(w *written) { w.unavailable = unavailable })
	return o.writeChild(d, path, want.ObjectMeta, want, "KeeperBudget")
}
