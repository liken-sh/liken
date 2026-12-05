package main

// A Service of the cluster's own, such as a LoadBalancer that devices
// outside the cluster reach, selects a broker's pod by the label
// mqtt.liken.sh/broker. The manual promises that label, so it is part
// of the operator's contract with the people who run it, and so are the
// names of the container ports that such a Service targets.

import (
	"fmt"
	"testing"
	"testing/synctest"
)

func TestABrokersPodCarriesTheLabelThatAServiceSelects(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		statefulSet, _, _ := storedBroker(t, w, managedBroker("house"))
		if got := statefulSet.Spec.Template.Labels[brokerLabel]; got != "house" {
			t.Errorf("the pod's label %s is %q, want %q", brokerLabel, got, "house")
		}
	})
}

func TestABrokersContainerPortsHaveTheNamesThatAServiceTargets(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		b := managedBroker("house")
		b.Spec.PlaintextPort = new(int32(1883))
		statefulSet, _, _ := storedBroker(t, w, b)
		var names []string
		for _, container := range statefulSet.Spec.Template.Spec.Containers {
			if container.Name != mosquittoContainer {
				continue
			}
			for _, port := range container.Ports {
				names = append(names, port.Name)
			}
		}
		if got, want := fmt.Sprint(names), "[mqtts mqtt]"; got != want {
			t.Errorf("Mosquitto's container ports are named %s, want %s", got, want)
		}
	})
}
