package main

// What these tests read: every reader of a copy's readiness, given a copy
// whose agent is ready and whose catchup container is not. The verdict
// reaches the budget and CopiesCaughtUp, and none of these readers.

import "testing"

// A running copy of one store whose agent and other containers are ready
// and whose catchup container reports the copy behind.
func behindCopy(build storeCopyBuilder, index int) *Pod {
	pod := build(housekeepingCatalog(), index, 3)
	pod.Status = PodStatus{Phase: podRunning, PodIP: "10.42.0.20"}
	for _, container := range pod.Spec.InitContainers {
		pod.Status.InitContainerStatuses = append(pod.Status.InitContainerStatuses,
			ContainerStatus{Name: container.Name, Ready: true})
	}
	for _, container := range pod.Spec.Containers {
		pod.Status.ContainerStatuses = append(pod.Status.ContainerStatuses,
			ContainerStatus{Name: container.Name, Ready: container.Name != catchupContainer})
	}
	return pod
}

func TestACopyThatIsBehindIsStillReadyToEveryOtherReader(t *testing.T) {
	cases := []struct {
		name  string
		ready func() bool
	}{
		{name: "the gossip slice lists copy 0 ready", ready: func() bool {
			slice := buildCatalogEndpoints("house", nil, []Pod{*behindCopy(catalogCopyOf, 0)})
			return slice.Endpoints[0].Conditions.Ready
		}},
		{name: "the gossip slice lists copy 1 ready", ready: func() bool {
			slice := buildCatalogEndpoints("house", nil, []Pod{*behindCopy(catalogCopyOf, 1)})
			return slice.Endpoints[0].Conditions.Ready
		}},
		{name: "the Catalog's and the Library's Ready read no pending pod", ready: func() bool {
			reason, _ := catalogPodBlocker(behindCopy(catalogCopyOf, 0))
			return reason == ""
		}},
		{name: "status.replicas counts the copy", ready: func() bool {
			pods := []*Pod{behindCopy(catalogCopyOf, 0), behindCopy(catalogCopyOf, 1)}
			return storeReplicaCount(pods, catalogContainer, 2).Ready == 2
		}},
		{name: "the backfill starts", ready: func() bool {
			return progressStoreListening([]*Pod{
				behindCopy(progressCopyOf, 0), behindCopy(progressCopyOf, 1),
			})
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if !c.ready() {
				t.Error("the reader counts the copy not ready, want ready while only catchup is not")
			}
		})
	}
}
