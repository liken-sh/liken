package main

// The volume of a managed Broker's retained messages: a claim template
// of the broker's StatefulSet, which the StatefulSet controller turns
// into the claim data-<broker>-0, and the lines of mosquitto.conf that
// save the messages there.

import (
	"fmt"
	"testing"
	"testing/synctest"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

// brokerWithStorage is the managed Broker bus with a volume of the size
// and the class given. An empty class names none.
func brokerWithStorage(size, class string) broker {
	b := managedBroker("bus")
	b.Spec.Storage = &brokerStorage{Size: size, StorageClassName: class}
	return b
}

// dataMount answers the mount of Mosquitto's container at
// /mosquitto/data, or nil when it has none.
func dataMount(statefulSet appsv1.StatefulSet) *corev1.VolumeMount {
	for _, mount := range statefulSet.Spec.Template.Spec.Containers[0].VolumeMounts {
		if mount.MountPath == "/mosquitto/data" {
			return &mount
		}
	}
	return nil
}

// A Broker without storage keeps its retained messages in memory, so
// its StatefulSet has no claim and Mosquitto saves nothing.
func TestABrokerWithoutStorageKeepsRetainedMessagesInMemory(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		statefulSet, _, config := storedBroker(t, w, managedBroker("bus"))
		if got := statefulSet.Spec.VolumeClaimTemplates; len(got) != 0 {
			t.Errorf("the StatefulSet has the claim templates %+v, want none", got)
		}
		if got := dataMount(statefulSet); got != nil {
			t.Errorf("Mosquitto mounts %+v at /mosquitto/data, want no mount", got)
		}
		file := config.Data[mosquittoConfigFile]
		for _, line := range []string{"persistence false"} {
			if !containsLine(file, line) {
				t.Errorf("mosquitto.conf is\n%s\nwant the line %q", file, line)
			}
		}
		for _, line := range []string{"persistence true", "persistence_location /mosquitto/data/"} {
			if containsLine(file, line) {
				t.Errorf("mosquitto.conf is\n%s\nwant no line %q", file, line)
			}
		}
	})
}

// A Broker with storage gets one claim template, data, that Mosquitto's
// container mounts at /mosquitto/data, and Mosquitto saves its retained
// messages there every minute and when it stops. Each row is a value
// that the manual states.
func TestABrokerWithStorageSavesRetainedMessagesOnItsClaim(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		statefulSet, _, config := storedBroker(t, w, brokerWithStorage("1Gi", "fast"))
		if len(statefulSet.Spec.VolumeClaimTemplates) != 1 {
			t.Fatalf("the StatefulSet has the claim templates %+v, want one", statefulSet.Spec.VolumeClaimTemplates)
		}
		claim := statefulSet.Spec.VolumeClaimTemplates[0]
		mount := dataMount(statefulSet)
		if mount == nil {
			t.Fatal("Mosquitto mounts nothing at /mosquitto/data")
		}
		file := config.Data[mosquittoConfigFile]
		cases := []struct {
			name      string
			got, want string
		}{
			{"the claim template's name", claim.Name, "data"},
			{"the claim's access modes", fmt.Sprint(claim.Spec.AccessModes), "[ReadWriteOnce]"},
			{"the claim's size", claim.Spec.Resources.Requests.Storage().String(), "1Gi"},
			{"the claim's class", fmt.Sprint(*claim.Spec.StorageClassName), "fast"},
			{"the volume that Mosquitto mounts", mount.Name, "data"},
			{"the claims kept when the Broker is deleted", string(statefulSet.Spec.PersistentVolumeClaimRetentionPolicy.WhenDeleted), "Retain"},
			{"the line persistence true", fmt.Sprint(containsLine(file, "persistence true")), "true"},
			{"the line persistence false", fmt.Sprint(containsLine(file, "persistence false")), "false"},
			{"the line persistence_location", fmt.Sprint(containsLine(file, "persistence_location /mosquitto/data/")), "true"},
			{"the line autosave_interval", fmt.Sprint(containsLine(file, "autosave_interval 60")), "true"},
			{"the line persistent_client_expiration", fmt.Sprint(containsLine(file, "persistent_client_expiration 7d")), "true"},
		}
		for _, c := range cases {
			if c.got != c.want {
				t.Errorf("%s is %q, want %q", c.name, c.got, c.want)
			}
		}
	})
}

// A Broker that names no class leaves the class out of the claim, so
// the cluster's default StorageClass provides the volume.
func TestABrokerWithNoStorageClassGetsTheClustersDefault(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		statefulSet, _, _ := storedBroker(t, w, brokerWithStorage("512Mi", ""))
		if len(statefulSet.Spec.VolumeClaimTemplates) != 1 {
			t.Fatalf("the StatefulSet has the claim templates %+v, want one", statefulSet.Spec.VolumeClaimTemplates)
		}
		if got := statefulSet.Spec.VolumeClaimTemplates[0].Spec.StorageClassName; got != nil {
			t.Errorf("the claim's class is %q, want none", *got)
		}
	})
}

// The CRD refuses a size that is not a quantity. The operator refuses it
// too, for a Broker that an API server stored without the CRD's rule,
// and writes no StatefulSet with a claim the API server would refuse.
func TestABrokerWithASizeThatIsNotAQuantityIsRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.putBroker(brokerWithStorage("a lot", ""))
		w.waitForIdle()
		if c := conditionOf(t, w.broker(t, "media", "bus"), conditionAvailable); c.Status != conditions.False || c.Reason != reasonSettingRefused {
			t.Errorf("Available is %s %s %q, want False %s", c.Status, c.Reason, c.Message, reasonSettingRefused)
		}
		var statefulSet appsv1.StatefulSet
		if w.api.stored(t, statefulSetsStore, "media", "bus", &statefulSet) {
			t.Error("the operator wrote a StatefulSet for a Broker whose size it refused")
		}
	})
}
