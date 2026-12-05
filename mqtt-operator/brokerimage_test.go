package main

// The image of a managed broker's pod: the Broker's spec.image when it
// has one, and the operator's MOSQUITTO_IMAGE when it does not (plan
// 06). Both containers of the pod run the same image, because the
// reloader is a script for the shell of the Mosquitto image.

import (
	"fmt"
	"testing"
	"testing/synctest"

	appsv1 "k8s.io/api/apps/v1"
)

const pinnedImage = "registry.example/mosquitto:pinned"

// imagesOf answers the image of each container of the broker's pod, by
// the container's name.
func imagesOf(deployment appsv1.Deployment) map[string]string {
	images := map[string]string{}
	for _, container := range deployment.Spec.Template.Spec.Containers {
		images[container.Name] = container.Image
	}
	return images
}

// brokerWithImage is a managed Broker with the spec.image given, or with
// none when the image is empty.
func brokerWithImage(name, image string) broker {
	b := managedBroker(name)
	b.Spec.Image = image
	return b
}

func TestBothContainersOfABrokersPodRunItsImage(t *testing.T) {
	cases := []struct {
		name  string
		image string
		want  string
	}{
		{"a Broker with no image", "", mosquittoImage},
		{"a Broker with an image", pinnedImage, pinnedImage},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				deployment, _, _ := storedBroker(t, w, brokerWithImage("bus", c.image))
				got := fmt.Sprint(imagesOf(deployment))
				want := fmt.Sprint(map[string]string{mosquittoContainer: c.want, reloaderContainer: c.want})
				if got != want {
					t.Errorf("the pod's containers run %s, want %s", got, want)
				}
			})
		})
	}
}

// The image is in the pod template, so a change of spec.image changes
// the template, and the Deployment's Recreate rollout replaces the pod.
func TestAChangeOfABrokersImageChangesItsPodTemplate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		first, _, _ := storedBroker(t, w, brokerWithImage("bus", ""))
		pinned, _, _ := storedBroker(t, w, brokerWithImage("bus", pinnedImage))
		unpinned, _, _ := storedBroker(t, w, brokerWithImage("bus", ""))

		steps := []struct {
			name string
			got  string
			want string
		}{
			{"before spec.image", imagesOf(first)[mosquittoContainer], mosquittoImage},
			{"with spec.image", imagesOf(pinned)[mosquittoContainer], pinnedImage},
			{"after spec.image is removed", imagesOf(unpinned)[mosquittoContainer], mosquittoImage},
		}
		for _, s := range steps {
			if s.got != s.want {
				t.Errorf("%s, the pod runs %q, want %q", s.name, s.got, s.want)
			}
		}
	})
}

// A cluster moves every broker to a new Mosquitto release by changing
// MOSQUITTO_IMAGE. A Broker with spec.image stays on its own image.
func TestANewMosquittoImageMovesEachBrokerWithNoImageOfItsOwn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.start(t)
		w.putBroker(brokerWithImage("bus", ""))
		w.putBroker(brokerWithImage("pinned", pinnedImage))
		w.waitForIdle()
		w.stop()
		w.settings.mosquittoImage = "registry.example/mosquitto:next"
		w.start(t)

		var bus, pinned appsv1.Deployment
		w.api.stored(t, deploymentsStore, "media", "bus", &bus)
		w.api.stored(t, deploymentsStore, "media", "pinned", &pinned)
		if got := imagesOf(bus); got[mosquittoContainer] != "registry.example/mosquitto:next" || got[reloaderContainer] != "registry.example/mosquitto:next" {
			t.Errorf("the Broker with no image runs %v, want registry.example/mosquitto:next in both containers", got)
		}
		if got := imagesOf(pinned); got[mosquittoContainer] != pinnedImage || got[reloaderContainer] != pinnedImage {
			t.Errorf("the Broker with an image runs %v, want %s in both containers", got, pinnedImage)
		}
	})
}
