package main

// The replacement of the stale durable copies of a store of two or more
// copies. A copy that starts on another node starts empty and refills
// from its peers, so the operator replaces one copy at a time, and only
// while every other copy has caught up. It evicts through the Eviction
// API in place of a delete, so the store's PodDisruptionBudget
// (budgets.go) refuses an eviction that would take a copy the others
// need. A stale copy that a drain or a person would also wait for waits
// here the same way.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/endedpods"
)

// EvictPod asks the API server to evict one pod. It answers true when
// the API server took the eviction, and false when a budget refused it
// with a 429, which a later pass tries again. A pod already gone is
// taken.
//
// The client does not wait out the 429: the API server refuses until a
// copy turns ready, which takes minutes, and the next pass asks again.
func EvictPod(ctx context.Context, c *apiclient.Client, namespace, name string) (bool, error) {
	body, err := json.Marshal(map[string]any{
		"apiVersion": pdbAPIVersion,
		"kind":       "Eviction",
		"metadata":   map[string]string{"name": name, "namespace": namespace},
	})
	if err != nil {
		return false, err
	}
	refused, cancel := context.WithCancel(ctx)
	cancel()
	err = c.WithContext(ctx).WithWaitContext(refused).
		RequestJSON(http.MethodPost, podsPath(namespace)+"/"+name+"/eviction", body, nil)
	switch {
	case errors.Is(err, apiclient.ErrThrottled):
		return false, nil
	case errors.Is(err, apiclient.ErrNotFound):
		return true, nil
	}
	return err == nil, err
}

// standStoreCopies stands every copy of one store from the pods the pass
// built, in index order, and returns the pod that stands for each copy
// after the pass. A store of one copy has no budget and no peer to wait
// for, so each copy goes through standPod, which deletes a stale copy.
//
// For two or more copies, the pass first reads every copy and stands the
// store's budget, so the budget exists before any eviction. The API
// server refuses every eviction under a budget the disruption controller
// has not observed yet, so the first eviction after a budget is created
// waits a pass or more.
//
// While no pod that connects to the broker can start in the namespace, a
// copy that is missing or that the kubelet ended starts without the
// containers that connect: the reporter of the catalog's first copy, and
// the recorder of the progress store's first copy. So the namespace keeps
// a durable copy of each store. A copy that runs is kept as it is. When
// the Broker has an address again, the copy without its client is stale,
// and the pass replaces it as it replaces any stale copy.
func (o *operator) standStoreCopies(ctx context.Context, catalog *NamespaceCatalog, store durableStore,
	desired []*Pod, now time.Time) ([]*Pod, error) {
	if err := o.withoutBrokerClientsWhileBlocked(ctx, catalog.Metadata.Namespace, desired); err != nil {
		return nil, err
	}
	pods := make([]*Pod, len(desired))
	if len(desired) < 2 {
		for index, pod := range desired {
			stood, err := o.standPod(ctx, pod, now)
			if err != nil {
				return pods, err
			}
			pods[index] = stood
		}
		return pods, o.standStoreBudget(ctx, catalog, store, pods, now)
	}
	var stale []int
	for index, pod := range desired {
		stood, diverged, err := o.standCopy(ctx, pod, now)
		if err != nil {
			return pods, err
		}
		pods[index] = stood
		if diverged {
			stale = append(stale, index)
		}
	}
	if err := o.standStoreBudget(ctx, catalog, store, pods, now); err != nil {
		return pods, err
	}
	_, suspended := budgetsSuspended(catalog)
	index, evict := nextEviction(pods, stale, suspended, now)
	if !evict {
		return pods, nil
	}
	pod := pods[index]
	evicted, err := EvictPod(ctx, o.client, pod.Metadata.Namespace, pod.Metadata.Name)
	if err != nil {
		return pods, err
	}
	if evicted {
		o.forgetPod(pod.Metadata.Namespace, pod.Metadata.Name)
		pods[index] = markedDeleted(pod, now)
	}
	return pods, nil
}

// withoutBrokerClientsWhileBlocked replaces each missing or ended copy
// with the copy without its broker client, while no pod that connects to
// the broker can start in the namespace.
func (o *operator) withoutBrokerClientsWhileBlocked(ctx context.Context, namespace string, desired []*Pod) error {
	blocked, err := o.clientsBlocked(ctx, namespace)
	if err != nil || blocked.reason == "" {
		return err
	}
	for index, pod := range desired {
		if !podConnectsToBus(&pod.Spec) {
			continue
		}
		live, err := o.keptPod(ctx, namespace, pod.Metadata.Name)
		if err != nil {
			return err
		}
		if live == nil || endedpods.Ended(live.Status.Phase) {
			desired[index] = withoutBrokerClient(pod)
		}
	}
	return nil
}

// withoutBrokerClient is a copy of a store without the containers that
// connect to the broker. A pod needs one container that is not a native
// sidecar, so when none is left, the store's agent runs as the container,
// as it does in a copy after the first.
func withoutBrokerClient(pod *Pod) *Pod {
	copied := *pod
	copied.Spec.Containers = slices.DeleteFunc(slices.Clone(pod.Spec.Containers), func(container Container) bool {
		return connectsToBus(&container)
	})
	copied.Spec.InitContainers = slices.Clone(pod.Spec.InitContainers)
	if len(copied.Spec.Containers) == 0 {
		for _, sidecar := range copied.Spec.InitContainers {
			copied.Spec.Containers = append(copied.Spec.Containers, replicaAgent(sidecar))
		}
		copied.Spec.InitContainers = nil
	}
	return &copied
}

// standCopy is standPod for one copy of a store of two or more, with the
// replacement of a stale copy left to the caller. It answers the pod
// that stands and whether that pod is of another template.
func (o *operator) standCopy(ctx context.Context, desired *Pod, now time.Time) (*Pod, bool, error) {
	if ready, err := o.prepareBusClient(ctx, &desired.Spec, desired.Metadata.Namespace); err != nil || !ready {
		if err != nil {
			return nil, false, err
		}
		live, err := o.keptPod(ctx, desired.Metadata.Namespace, desired.Metadata.Name)
		return live, false, err
	}
	if err := stampTemplateHash(&desired.Metadata, desired.Spec); err != nil {
		return nil, false, err
	}
	live, err := o.readPod(ctx, desired.Metadata.Namespace, desired.Metadata.Name)
	if err != nil && !errors.Is(err, apiclient.ErrNotFound) {
		return nil, false, err
	}
	if err != nil || live.Metadata.DeletionTimestamp != "" ||
		sameTemplate(&live.Metadata, &desired.Metadata) {
		stood, err := o.standPod(ctx, desired, now)
		return stood, false, err
	}
	return live, true, nil
}

// nextEviction picks the one stale copy this pass evicts, if any. No
// copy is evicted while any copy of the store is not ready, because the
// copy that is behind needs its peers. The exception is a stale copy
// that is itself the only copy not ready, because its template can be
// the fault the new template fixes. Among the rest, the highest index
// goes first and copy 0, which carries the reporter, goes last.
//
// A copy the scheduler cannot place is left out of the copies that are
// not ready, as the budget leaves it out, because it never turns ready
// and would hold every release for good. A Catalog whose budgets a
// person suspended drops the readiness gate alone: a copy that runs and
// has not caught up holds nothing, and a copy that does not run yet, such
// as the one the last pass evicted, still holds the next eviction.
func nextEviction(pods []*Pod, stale []int, suspended bool, now time.Time) (int, bool) {
	if len(stale) == 0 {
		return 0, false
	}
	holds := copyReady
	if suspended {
		holds = copyRuns
	}
	var notReady []int
	for index, pod := range pods {
		if !holds(pod) && !(pod != nil && unplaceable(pod, now)) {
			notReady = append(notReady, index)
		}
	}
	switch {
	case len(notReady) == 0:
		return stale[len(stale)-1], true
	case len(notReady) == 1:
		for _, index := range stale {
			if index == notReady[0] {
				return index, true
			}
		}
	}
	return 0, false
}

// Whether one copy runs, whether or not it has caught up.
func copyRuns(pod *Pod) bool {
	return pod != nil && pod.Status.Phase == podRunning && pod.Metadata.DeletionTimestamp == ""
}

// Whether one copy runs and the kubelet's Ready condition on it is True,
// which it is only when every container, catchup included, is ready. The
// API server's eviction and the budget read the same condition. An absent
// copy is not ready, because it has yet to start and fill.
func copyReady(pod *Pod) bool {
	if !copyRuns(pod) {
		return false
	}
	return slices.ContainsFunc(pod.Status.Conditions, func(condition PodCondition) bool {
		return condition.Type == podReady && condition.Status == conditionIsTrue
	})
}
