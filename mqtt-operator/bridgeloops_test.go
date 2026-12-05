package main

// A bridge copies each message that matches its topics, also one that
// another bridge copied. So two bridges that copy the same topics
// between two brokers, one each way, copy each message back and forth
// without end, and the operator refuses the second of them.

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

func TestFiltersOverlapWhenOneTopicMatchesBoth(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"weather/now", "weather/now", true},
		{"weather/#", "weather/now/wind", true},
		{"weather/#", "weather", true},
		{"#", "players/a/b/status", true},
		{"players/+/+/status", "players/den/tv/+", true},
		{"players/+/status", "players/den/tv/status", false},
		{"weather/now", "weather/later", false},
		{"weather", "weather/now", false},
		{"liken/media/players/#", "media/players/#", false},
	}
	for _, c := range cases {
		if got := filtersOverlap(c.a, c.b); got != c.want {
			t.Errorf("filtersOverlap(%q, %q) = %t, want %t", c.a, c.b, got, c.want)
		}
		if got := filtersOverlap(c.b, c.a); got != c.want {
			t.Errorf("filtersOverlap(%q, %q) = %t, want %t", c.b, c.a, got, c.want)
		}
	}
}

// weatherBridge is a Bridge in namespace from its Broker bus to the
// Broker bus of the other namespace, created at the minute given.
func weatherBridge(namespace, other string, minute int, topics ...bridgeTopic) bridge {
	return bridge{
		ObjectMeta: metav1.ObjectMeta{Name: "weather", Namespace: namespace,
			CreationTimestamp: metav1.NewTime(time.Date(2026, 12, 4, 12, minute, 0, 0, time.UTC))},
		Spec: bridgeSpec{Local: bridgeLocal{BrokerName: "bus"}, Remote: bridgeRemote{BrokerName: "bus", Namespace: other},
			Topics: topics},
	}
}

func connectedOfBridge(t *testing.T, w *world, namespace string) condition {
	t.Helper()
	c, found := conditions.Find(w.bridge(t, namespace, "weather").Status.Conditions, conditionConnected)
	if !found {
		t.Fatalf("the Bridge %s/weather has no %s condition", namespace, conditionConnected)
	}
	return c
}

func TestTheLaterOfTwoBridgesThatCopyTheSameTopicsBackIsRefused(t *testing.T) {
	cases := []struct {
		name     string
		media    []bridgeTopic
		home     []bridgeTopic
		wantLoop bool
	}{
		{"one Both topic and one Out topic",
			[]bridgeTopic{{Pattern: "weather/#", Direction: directionBoth}},
			[]bridgeTopic{{Pattern: "weather/now", Direction: directionOut}}, true},
		{"an In topic and an In topic",
			[]bridgeTopic{{Pattern: "weather/#", Direction: directionIn}},
			[]bridgeTopic{{Pattern: "#", Direction: directionIn}}, true},
		{"prefixes that map each topic back",
			[]bridgeTopic{{Pattern: "now", Direction: directionOut, LocalPrefix: "weather/", RemotePrefix: "outside/"}},
			[]bridgeTopic{{Pattern: "now", Direction: directionOut, LocalPrefix: "outside/", RemotePrefix: "weather/"}}, true},
		{"a Both topic and an In topic",
			[]bridgeTopic{{Pattern: "weather/#", Direction: directionBoth}},
			[]bridgeTopic{{Pattern: "weather/#", Direction: directionIn}}, true},
		{"a prefix that puts the copy where nothing copies it back",
			[]bridgeTopic{{Pattern: "weather/#", Direction: directionOut}},
			[]bridgeTopic{{Pattern: "weather/#", Direction: directionOut, RemotePrefix: "outside/"}}, false},
		{"topics that copy one way each",
			[]bridgeTopic{{Pattern: "weather/#", Direction: directionOut}},
			[]bridgeTopic{{Pattern: "weather/#", Direction: directionIn}}, false},
		{"topics that do not overlap",
			[]bridgeTopic{{Pattern: "players/#", Direction: directionBoth}},
			[]bridgeTopic{{Pattern: "weather/#", Direction: directionBoth}}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				w.putBroker(managedBroker("bus"))
				w.putBroker(*inNamespaceOf("home", managedBroker("bus")))
				w.waitForIdle()
				// The Bridge in media is older, so it is the one that stays,
				// though home/weather comes first by namespace and name.
				w.putBridge(weatherBridge("media", "home", 10, c.media...))
				w.putBridge(weatherBridge("home", "media", 30, c.home...))
				w.waitForIdle()

				if got := connectedOfBridge(t, w, "media"); got.Reason == reasonLoop {
					t.Errorf("the older Bridge media/weather is %s %s %q, want it kept", got.Status, got.Reason, got.Message)
				}
				got := connectedOfBridge(t, w, "home")
				var secret corev1.Secret
				w.api.stored(t, secretsStore, "home", "bus-bridges", &secret)
				written := strings.Contains(string(secret.Data[bridgesFile]), "for the Bridge home/weather.\n")
				var reasons []string
				for _, event := range w.api.recorded.About(bridgeKind, "weather") {
					reasons = append(reasons, event.Reason)
				}
				switch {
				case c.wantLoop && (got.Status != conditions.False || got.Reason != reasonLoop || written || !slices.Contains(reasons, reasonLoop)):
					t.Errorf("the newer Bridge home/weather is %s %s %q, with a file: %t, and Events %v, want False %s, no file, and an Event",
						got.Status, got.Reason, got.Message, written, reasons, reasonLoop)
				case !c.wantLoop && (got.Reason == reasonLoop || !written):
					t.Errorf("the Bridge home/weather is %s %s %q, with a file: %t, want it written", got.Status, got.Reason, got.Message, written)
				}
			})
		})
	}
}

// Two Bridges that copy a topic along a chain of three Brokers copy
// each message once on each step, so neither one is refused.
func TestBridgesAlongAChainOfBrokersDoNotLoop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		for _, namespace := range []string{"media", "home", "garage"} {
			w.putBroker(*inNamespaceOf(namespace, managedBroker("bus")))
		}
		w.waitForIdle()
		w.putBridge(weatherBridge("media", "home", 10, bridgeTopic{Pattern: "weather/#", Direction: directionOut}))
		w.putBridge(weatherBridge("home", "garage", 30, bridgeTopic{Pattern: "weather/#", Direction: directionOut}))
		w.waitForIdle()
		for _, namespace := range []string{"media", "home"} {
			if got := connectedOfBridge(t, w, namespace); got.Reason == reasonLoop {
				t.Errorf("the Bridge %s/weather is %s %s %q, want it written", namespace, got.Status, got.Reason, got.Message)
			}
		}
	})
}
