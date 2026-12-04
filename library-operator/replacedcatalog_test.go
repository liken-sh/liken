package main

// What these tests read: the Catalog's Ready condition while the
// operator replaces the catalog pod itself, because the template it
// builds has changed. The kubelet stops a deleted pod and leaves it
// Failed with no reason until the API server removes it, and that pod
// is not one the kubelet ended.

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

// readyEvents is the Events of a list that the Ready condition posted.
func readyEvents(events []posted) []posted {
	var out []posted
	for _, event := range events {
		switch event.Reason {
		case catalogReasonStanding, catalogReasonPodPending, catalogReasonPodFailed:
			out = append(out, event)
		}
	}
	return out
}

// readyMessage is the message of a Catalog's Ready condition.
func readyMessage(catalog *NamespaceCatalog) string {
	for _, condition := range catalog.Status.Conditions {
		if condition.Type == catalogConditionReady {
			return condition.Message
		}
	}
	return ""
}

func TestACatalogPodThatTheOperatorReplacesPostsNoPodFailedEvent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := newFakeCluster()
		cluster.gracefulPodDeletes = true
		seedCatalog(cluster, "house", "house")
		cluster.pods["house-catalog-0"] = readyCatalogPod("house", "house")
		operator := testOperator(t, cluster)
		var messages []string
		pass := func(change func(pods map[string]*Pod)) {
			cluster.mutex.Lock()
			change(cluster.pods)
			cluster.mutex.Unlock()
			operator.reconcileCatalogs(t.Context(), oneNamespace("house", cluster.heldCatalog("house")),
				nil, nil, time.Now())
			messages = append(messages, readyMessage(cluster.heldCatalog("house")))
			time.Sleep(backstopInterval)
		}

		pass(func(map[string]*Pod) {})
		// A new release of the operator builds another template, so the
		// pass deletes the pod.
		pass(func(pods map[string]*Pod) {
			pods["house-catalog-0"].Metadata.Annotations[templateHashAnnotation] = "an-older-template"
		})
		// The kubelet stops the deleted pod's containers.
		pass(func(pods map[string]*Pod) {
			pods["house-catalog-0"].Status = PodStatus{Phase: podFailed}
		})
		// The API server removes the pod, and the pass creates the new one.
		pass(func(pods map[string]*Pod) { delete(pods, "house-catalog-0") })
		pass(func(pods map[string]*Pod) {
			pods["house-catalog-0"].Status = readyCatalogPod("house", "house").Status
		})

		// The recorder counts a repeat of an Event on the first one, so
		// the Standing after the replacement is the first Event's count.
		want := []posted{
			{"Normal", catalogReasonStanding, "the namespace catalog stands with 0 member agents"},
			{"Normal", catalogReasonPodPending, deletedPodMessage},
		}
		assertPosted(t, readyEvents(postedAbout(cluster, "Catalog", "house")), want)
		if count := cluster.recorded.About("Catalog", "house")[0].Count; count != 2 {
			t.Errorf("the Standing Event was posted %d times, want 2", count)
		}
		// The old pod is present from the pass that deletes it until the
		// API server removes it, and the condition says so on each pass.
		if got := messages[1:3]; !slices.Equal(got, []string{deletedPodMessage, deletedPodMessage}) {
			t.Errorf("Ready messages while the old pod is present = %q, want %q twice", got, deletedPodMessage)
		}
	})
}

// deleting is a catalog pod with a deletionTimestamp, in a phase, with
// the reason the kubelet wrote, if any.
func deleting(phase, reason string) *Pod {
	pod := readyCatalogPod("house", "house")
	pod.Metadata.DeletionTimestamp = "2026-12-04T12:00:00Z"
	pod.Status.Phase = phase
	pod.Status.Reason = reason
	return pod
}

// A pod that someone deleted is on its way to its replacement, and the
// kubelet did not end it. A pod that the kubelet ended keeps PodFailed
// while it is deleted, because a finalizer can keep it.
func TestADeletedCatalogPodIsPendingUnlessTheKubeletEndedIt(t *testing.T) {
	cases := []struct {
		name    string
		pod     *Pod
		reason  string
		message string
	}{
		{name: "a deleted pod that still runs", pod: deleting(podRunning, ""),
			reason: catalogReasonPodPending, message: deletedPodMessage},
		{name: "a deleted pod that the kubelet stopped", pod: deleting(podFailed, ""),
			reason: catalogReasonPodPending, message: deletedPodMessage},
		{name: "a deleted pod that exited zero", pod: deleting(podSucceeded, ""),
			reason: catalogReasonPodPending, message: deletedPodMessage},
		{name: "a pod the kubelet evicted and the pass deleted", pod: deleting(podFailed, "Evicted"),
			reason: catalogReasonPodFailed, message: "the kubelet ended the catalog pod: Evicted"},
	}
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			reason, message := catalogPodBlocker(one.pod)

			if reason != one.reason || message != one.message {
				t.Errorf("blocker = %q %q, want %q %q", reason, message, one.reason, one.message)
			}
		})
	}
}

// A copy of a store of two or more that the pass evicts is also being
// replaced, so the pass that evicts it reports it the way the next pass
// reads it, with its deletionTimestamp.
func TestAnEvictedCatalogCopyIsReportedAsBeingReplaced(t *testing.T) {
	cluster := newFakeCluster()
	catalog := threeCopyCatalog(cluster)
	for index := range 3 {
		seedCopy(cluster, catalog, index, true, true)
	}
	observedBudget(cluster, catalog, 3, 1)

	pods, err := testOperator(t, cluster).standCatalogPods(t.Context(), catalog, testNow)
	if err != nil {
		t.Fatal(err)
	}

	reason, message := catalogPodsBlocker(pods)
	if reason != catalogReasonPodPending || message != deletedPodMessage {
		t.Errorf("blocker = %q %q, want %q %q", reason, message, catalogReasonPodPending, deletedPodMessage)
	}
}
