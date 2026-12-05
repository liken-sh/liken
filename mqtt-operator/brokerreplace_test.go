package main

// The replacement of a broker's workload. Two Mosquittos with the same
// bridges take over each other's bridge sessions on the remote end, and
// clients split between them, so the old pod stops before the new
// StatefulSet exists. The operator deletes the old object with the
// propagation policy Foreground, and the API server keeps that object
// until the garbage collector has deleted its pod. The fake API server
// keeps it too, and each test removes it, as the garbage collector does.

import (
	"slices"
	"testing"
	"testing/synctest"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

// earlierDeployment is the Deployment of the Broker bus that a release
// before the StatefulSet wrote.
func earlierDeployment() appsv1.Deployment {
	return appsv1.Deployment{
		TypeMeta: metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"},
		ObjectMeta: metav1.ObjectMeta{Name: "bus", Namespace: "media",
			Labels: map[string]string{brokerLabel: "bus", managedByLabel: managedByValue},
			OwnerReferences: []metav1.OwnerReference{{APIVersion: brokerAPIVersion, Kind: brokerKind, Name: "bus",
				UID: "uid-media-bus", Controller: new(true)}}},
		Spec: appsv1.DeploymentSpec{Replicas: new(int32(1)),
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{brokerLabel: "bus"}},
			Strategy: appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType}},
		Status: appsv1.DeploymentStatus{AvailableReplicas: 1},
	}
}

func TestABrokersDeploymentStopsBeforeItsStatefulSetStarts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.putBroker(managedBroker("bus"))
		w.api.put(deploymentsStore, earlierDeployment())
		w.start(t)
		w.waitForIdle()

		if got, want := w.api.deleted(), "apps/v1/deployments media/bus Foreground"; !slices.Contains(got, want) {
			t.Errorf("the operator sent the deletions %q, want %q", got, want)
		}
		var statefulSet appsv1.StatefulSet
		if w.api.stored(t, statefulSetsStore, "media", "bus", &statefulSet) {
			t.Error("the operator wrote the StatefulSet bus while the Deployment bus and its pod exist")
		}
		var service corev1.Service
		if !w.api.stored(t, servicesStore, "media", "bus", &service) {
			t.Error("the operator wrote no Service bus while the Deployment bus stops")
		}
		if c := conditionOf(t, w.broker(t, "media", "bus"), conditionAvailable); c.Status != conditions.False || c.Reason != reasonPreviousPodStopping {
			t.Errorf("Available is %s %s %q while the Deployment's pod stops, want False %s", c.Status, c.Reason, c.Message, reasonPreviousPodStopping)
		}

		w.api.remove(deploymentsStore, "media", "bus")
		w.waitForIdle()
		if !w.api.stored(t, statefulSetsStore, "media", "bus", &statefulSet) {
			t.Fatal("the operator wrote no StatefulSet bus after the Deployment bus was gone")
		}
		if c := conditionOf(t, w.broker(t, "media", "bus"), conditionAvailable); c.Status != conditions.False || c.Reason != reasonStatefulSetUnavailable {
			t.Errorf("Available is %s %s %q, want False %s until the StatefulSet's pod is available", c.Status, c.Reason, c.Message, reasonStatefulSetUnavailable)
		}
		if got := w.api.deleted(); len(got) != 1 {
			t.Errorf("the operator sent the deletions %q, want one", got)
		}
	})
}

// The claim templates of a StatefulSet cannot change, so a change of
// spec.storage replaces the StatefulSet: the operator deletes it, its
// pod stops, and the operator creates it again with the new claim
// templates. The claim stays, because its retention is Retain.
func TestAChangeOfStorageReplacesTheStatefulSetAfterItsPodStops(t *testing.T) {
	cases := []struct {
		name          string
		before, after broker
		claims        int
	}{
		{"adding storage", managedBroker("bus"), brokerWithStorage("1Gi", ""), 1},
		{"removing storage", brokerWithStorage("1Gi", ""), managedBroker("bus"), 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				before, _, _ := storedBroker(t, w, c.before)
				w.putBroker(c.after)
				w.waitForIdle()

				if got, want := w.api.deleted(), "apps/v1/statefulsets media/bus Foreground"; !slices.Contains(got, want) {
					t.Errorf("the operator sent the deletions %q, want %q", got, want)
				}
				var stopping appsv1.StatefulSet
				w.api.stored(t, statefulSetsStore, "media", "bus", &stopping)
				if got, want := len(stopping.Spec.VolumeClaimTemplates), len(before.Spec.VolumeClaimTemplates); got != want {
					t.Errorf("while its pod stops, the StatefulSet has %d claim templates, want the %d it had", got, want)
				}
				if c := conditionOf(t, w.broker(t, "media", "bus"), conditionAvailable); c.Status != conditions.False || c.Reason != reasonPreviousPodStopping {
					t.Errorf("Available is %s %s %q while the StatefulSet's pod stops, want False %s", c.Status, c.Reason, c.Message, reasonPreviousPodStopping)
				}

				w.api.remove(statefulSetsStore, "media", "bus")
				w.waitForIdle()
				var after appsv1.StatefulSet
				if !w.api.stored(t, statefulSetsStore, "media", "bus", &after) {
					t.Fatal("the operator wrote no StatefulSet bus after the old one was gone")
				}
				if got := len(after.Spec.VolumeClaimTemplates); got != c.claims {
					t.Errorf("the new StatefulSet has %d claim templates, want %d", got, c.claims)
				}
			})
		})
	}
}
