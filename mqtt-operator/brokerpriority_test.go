package main

// The priority of a managed broker's pod: the Broker's
// spec.priorityClassName when it has one, and the cluster's default
// priority when it does not.

import (
	"testing"
	"testing/synctest"
)

func TestABrokersPodTakesItsPriorityClass(t *testing.T) {
	cases := []struct {
		name              string
		priorityClassName string
	}{
		{"a Broker with no priority class", ""},
		{"a Broker with a priority class", "infrastructure"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				b := managedBroker("bus")
				b.Spec.PriorityClassName = c.priorityClassName
				statefulSet, _, _ := storedBroker(t, w, b)
				got := statefulSet.Spec.Template.Spec.PriorityClassName
				if got != c.priorityClassName {
					t.Errorf("the pod's priority class is %q, want %q", got, c.priorityClassName)
				}
			})
		})
	}
}
