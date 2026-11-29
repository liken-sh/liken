package main

// The PodDisruptionBudget over the durable copies of one store. A drain
// that evicts through the Eviction API waits while a copy is behind, and
// the operator's own replacement of a stale copy evicts through the same
// API (copyevictions.go), so neither takes a second copy while one copy
// refills from its peers. A copy is behind while its catchup container
// is not ready, which the disruption controller counts as unhealthy.

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/memo"
)

const pdbAPIVersion = "policy/v1"

// The annotation on a Catalog that suspends both budgets, with the
// reason as its value. A person sets it to let a drain take copies that
// are behind. Deleting a budget by hand does not work, because the next
// pass writes it again.
const suspendBudgetsAnnotation = "library.liken.sh/suspend-disruption-budgets"

// IfHealthyBudget lets the API server evict a copy that is not ready
// while the healthy copies meet the minimum. So a drain can take the
// copy that is behind, and no copy that is ready.
const ifHealthyBudget = "IfHealthyBudget"

// How long the scheduler must refuse a copy before the budget stops
// counting it. A copy that was just created still counts, so a
// replacement in progress cannot let a drain take a second ready copy.
const unplaceableGrace = 5 * time.Minute

// The scheduler's reason on a PodScheduled condition it set False
// because no node fits the pod.
const podReasonUnschedulable = "Unschedulable"

// PodDisruptionBudget is the part of a policy/v1 PodDisruptionBudget that
// the operator writes, and the status the API server decides an eviction
// from.
type PodDisruptionBudget struct {
	APIVersion string                    `json:"apiVersion,omitempty"`
	Kind       string                    `json:"kind,omitempty"`
	Metadata   ObjectMeta                `json:"metadata"`
	Spec       PodDisruptionBudgetSpec   `json:"spec"`
	Status     PodDisruptionBudgetStatus `json:"status,omitzero"`
}

// MinAvailable is an integer. The copies' controller is the Catalog,
// which has no scale subresource, and the disruption controller computes
// maxUnavailable or a percentage only from a scale.
type PodDisruptionBudgetSpec struct {
	MinAvailable               int            `json:"minAvailable"`
	Selector                   *LabelSelector `json:"selector,omitempty"`
	UnhealthyPodEvictionPolicy string         `json:"unhealthyPodEvictionPolicy,omitempty"`
}

type PodDisruptionBudgetStatus struct {
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	DisruptionsAllowed int32 `json:"disruptionsAllowed"`
	CurrentHealthy     int32 `json:"currentHealthy"`
	DesiredHealthy     int32 `json:"desiredHealthy"`
	ExpectedPods       int32 `json:"expectedPods"`
}

func budgetsPath(namespace string) string {
	return "/apis/" + pdbAPIVersion + "/namespaces/" + namespace + "/poddisruptionbudgets"
}

func GetPodDisruptionBudget(ctx context.Context, c *apiclient.Client, namespace, name string) (*PodDisruptionBudget, error) {
	budget := &PodDisruptionBudget{}
	if err := c.WithContext(ctx).RequestJSON(http.MethodGet, budgetsPath(namespace)+"/"+name, nil, budget); err != nil {
		return nil, err
	}
	return budget, nil
}

func CreatePodDisruptionBudget(ctx context.Context, c *apiclient.Client, budget *PodDisruptionBudget) (*PodDisruptionBudget, error) {
	body, err := json.Marshal(budget)
	if err != nil {
		return nil, err
	}
	created := &PodDisruptionBudget{}
	if err := c.WithContext(ctx).RequestJSON(http.MethodPost, budgetsPath(budget.Metadata.Namespace), body, created); err != nil {
		return nil, err
	}
	return created, nil
}

// UpdatePodDisruptionBudget writes the whole budget back. The
// resourceVersion in the body makes the write conditional.
func UpdatePodDisruptionBudget(ctx context.Context, c *apiclient.Client, budget *PodDisruptionBudget) (*PodDisruptionBudget, error) {
	body, err := json.Marshal(budget)
	if err != nil {
		return nil, err
	}
	written := &PodDisruptionBudget{}
	path := budgetsPath(budget.Metadata.Namespace) + "/" + budget.Metadata.Name
	if err := c.WithContext(ctx).RequestJSON(http.MethodPut, path, body, written); err != nil {
		return nil, err
	}
	return written, nil
}

// DeletePodDisruptionBudget removes one budget. An absent budget is
// success.
func DeletePodDisruptionBudget(ctx context.Context, c *apiclient.Client, namespace, name string) error {
	err := c.WithContext(ctx).RequestJSON(http.MethodDelete, budgetsPath(namespace)+"/"+name, nil, nil)
	if errors.Is(err, apiclient.ErrNotFound) {
		return nil
	}
	return err
}

func (b *PodDisruptionBudget) GetObjectMeta() memo.Meta { return &b.Metadata }

// The budget of one store, with the minimum the placeable copies give.
func buildStoreBudget(catalog *NamespaceCatalog, store durableStore, minAvailable int) *PodDisruptionBudget {
	return &PodDisruptionBudget{
		APIVersion: pdbAPIVersion,
		Kind:       "PodDisruptionBudget",
		Metadata: ObjectMeta{
			Name:            store.base,
			Namespace:       catalog.Metadata.Namespace,
			Labels:          map[string]string{scannerLabelKey: budgetLabelValue},
			OwnerReferences: []OwnerReference{catalogObjectOwner(catalog)},
		},
		Spec: PodDisruptionBudgetSpec{
			MinAvailable:               minAvailable,
			Selector:                   &LabelSelector{MatchLabels: map[string]string{storeLabelKey: store.label}},
			UnhealthyPodEvictionPolicy: ifHealthyBudget,
		},
	}
}

// The name label every budget carries, which the operator's watch of the
// budgets selects.
const budgetLabelValue = "library-budget"

// The copies the budget leaves out, by name: each one the scheduler has
// refused with Unschedulable for the grace. A budget that counted such a
// copy would admit no eviction for as long as the copy cannot run.
func unplaceableCopies(pods []*Pod, now time.Time) []string {
	var names []string
	for _, pod := range pods {
		if pod != nil && unplaceable(pod, now) {
			names = append(names, pod.Metadata.Name)
		}
	}
	return names
}

// The verdict is the API server's own lastTransitionTime, so a restarted
// operator holds the verdict the one before it held. The backstop pass
// reads it again after the grace ends.
func unplaceable(pod *Pod, now time.Time) bool {
	for _, condition := range pod.Status.Conditions {
		if condition.Type == podScheduled && condition.Status == conditionIsFalse &&
			condition.Reason == podReasonUnschedulable && !condition.LastTransitionTime.IsZero() {
			return now.Sub(condition.LastTransitionTime) >= unplaceableGrace
		}
	}
	return false
}

// The reason a Catalog's budgets are suspended, or an empty string.
func budgetsSuspended(catalog *NamespaceCatalog) (string, bool) {
	reason, held := catalog.Metadata.Annotations[suspendBudgetsAnnotation]
	return reason, held
}

// standStoreBudget writes the budget of one store, from the copies the
// pass stands. A store of fewer than two placeable copies has no budget,
// and neither has a Catalog whose budgets are suspended. A budget is
// written only where it differs from the one the pass builds.
func (o *operator) standStoreBudget(ctx context.Context, catalog *NamespaceCatalog, store durableStore,
	pods []*Pod, now time.Time) error {
	namespace := catalog.Metadata.Namespace
	extra, err := o.copiesAbove(ctx, namespace, store, len(pods))
	if err != nil {
		return err
	}
	placeable := len(pods) + extra - len(unplaceableCopies(pods, now))
	live, err := o.watched.readBudget(ctx, namespace, store.base)
	if err != nil && !errors.Is(err, apiclient.ErrNotFound) {
		return err
	}
	if _, suspended := budgetsSuspended(catalog); suspended || placeable < 2 {
		if live == nil {
			return nil
		}
		return DeletePodDisruptionBudget(ctx, o.client, namespace, store.base)
	}
	desired := buildStoreBudget(catalog, store, placeable-1)
	key := memo.Key(&desired.Metadata)
	if live == nil {
		_, err := memo.Written(o.versions.budgets, key, func() (*PodDisruptionBudget, error) {
			return CreatePodDisruptionBudget(ctx, o.client, desired)
		})
		if errors.Is(err, apiclient.ErrConflict) {
			return nil
		}
		return err
	}
	if sameBudget(live, desired) {
		return nil
	}
	desired.Metadata.ResourceVersion = live.Metadata.ResourceVersion
	_, err = memo.Written(o.versions.budgets, key, func() (*PodDisruptionBudget, error) {
		return UpdatePodDisruptionBudget(ctx, o.client, desired)
	})
	if errors.Is(err, apiclient.ErrConflict) {
		return nil
	}
	return err
}

// copiesAbove counts the copies of a store that stand at or above the
// count the pass stands, which the sweep takes down after the budget is
// written. Each one is a copy a drain could take, so the minimum counts
// it until it is gone. The copies are numbered from zero with no gaps, so
// the count ends at the first name with no copy.
func (o *operator) copiesAbove(ctx context.Context, namespace string, store durableStore, from int) (int, error) {
	count := 0
	for index := from; ; index++ {
		pod, err := o.readPod(ctx, namespace, store.replicaName(index))
		if errors.Is(err, apiclient.ErrNotFound) {
			return count, nil
		}
		if err != nil {
			return count, err
		}
		if pod.Metadata.Labels[storeLabelKey] != store.label {
			return count, nil
		}
		count++
	}
}

// Whether a live budget states what the pass built: the spec, the label,
// and the owner.
func sameBudget(live, desired *PodDisruptionBudget) bool {
	return live.Spec.MinAvailable == desired.Spec.MinAvailable &&
		live.Spec.UnhealthyPodEvictionPolicy == desired.Spec.UnhealthyPodEvictionPolicy &&
		live.Spec.Selector != nil &&
		maps.Equal(live.Spec.Selector.MatchLabels, desired.Spec.Selector.MatchLabels) &&
		live.Metadata.Labels[scannerLabelKey] == budgetLabelValue &&
		slices.Equal(live.Metadata.OwnerReferences, desired.Metadata.OwnerReferences)
}
