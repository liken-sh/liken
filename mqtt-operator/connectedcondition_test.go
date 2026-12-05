package main

// The Connected condition of a Bridge across Mosquitto's reloads and
// the operator's restarts. Mosquitto publishes 0 on a bridge's state
// topic as each attempt to connect starts and 1 when the connection
// opens, retained, and keeps the last state of a connection that a
// reload removed. The drill of plan 05 found each case here on a
// physical machine.

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

// reasonsOf answers the reasons of the Events about the Bridge
// home-assistant, in the order they were posted.
func reasonsOf(w *world) []string {
	var reasons []string
	for _, event := range w.api.recorded.About(bridgeKind, "home-assistant") {
		reasons = append(reasons, event.Reason)
	}
	return reasons
}

// A Bridge that goes back to its earlier settings gets a connection name
// that Mosquitto has not run. The retained 1 of the earlier connection
// is from before the reload that removed it, so it says nothing about
// the settings that Mosquitto has not loaded yet.
func TestABridgeChangedBackToEarlierSettingsIsConnectingUntilMosquittoRunsThem(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, local := bridgeWorld(t)
		first := connectionName(t, w)
		local.publish(stateTopic(first), "1")
		w.waitForIdle()

		b := w.bridge(t, "media", "home-assistant")
		earlier := slices.Clone(b.Spec.Topics)
		b.Spec.Topics = append(b.Spec.Topics, bridgeTopic{Pattern: "plays/+/+/status", Direction: directionOut})
		w.putBridge(b)
		w.waitForIdle()
		b = w.bridge(t, "media", "home-assistant")
		b.Spec.Topics = earlier
		w.putBridge(b)
		w.waitForIdle()

		if got := connectionName(t, w); got == first {
			t.Errorf("after the Bridge went back to its earlier topics, its connection is %s again, whose retained state is from before a reload removed it", got)
		}
		if c := connectedOf(t, w); c.Status != conditions.Unknown || c.Reason != reasonConnecting {
			t.Errorf("before Mosquitto runs the settings again, Connected is %s %s %q, want Unknown %s", c.Status, c.Reason, c.Message, reasonConnecting)
		}
	})
}

// Mosquitto publishes 0 as each attempt to connect starts, so a new
// connection's 0 and then its 1 are one connection that opened.
func TestANewConnectionIsConnectingAndThenConnected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, local := bridgeWorld(t)
		topic := stateTopic(connectionName(t, w))
		local.publish(topic, "0")
		w.waitForIdle()
		if c := connectedOf(t, w); c.Status != conditions.Unknown || c.Reason != reasonConnecting {
			t.Errorf("after the first 0, Connected is %s %s %q, want Unknown %s", c.Status, c.Reason, c.Message, reasonConnecting)
		}
		local.publish(topic, "1")
		w.waitForIdle()
		if got, want := reasonsOf(w), []string{reasonConnecting, reasonConnected}; !slices.Equal(got, want) {
			t.Errorf("the Bridge's Events have the reasons %v, want %v", got, want)
		}
	})
}

// A restart of the operator reads the same retained state that the last
// copy read, so the condition does not change, and no Event is posted.
func TestARestartOfTheOperatorKeepsAnUnchangedCondition(t *testing.T) {
	cases := []struct {
		name     string
		payloads []string
		reason   string
	}{
		{"connected", []string{"1"}, reasonConnected},
		{"disconnected", []string{"1", "0"}, reasonDisconnected},
		{"connecting", []string{"0"}, reasonConnecting},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w, local := bridgeWorld(t)
				topic := stateTopic(connectionName(t, w))
				for _, payload := range tc.payloads {
					local.publish(topic, payload)
					w.waitForIdle()
				}
				before, posted := connectedOf(t, w), len(reasonsOf(w))
				local.mu.Lock()
				local.retainedLate = time.Second
				local.mu.Unlock()

				w.stop()
				w.start(t)
				w.waitForIdle()

				after := connectedOf(t, w)
				if after.Reason != tc.reason || after.Status != before.Status || !after.LastTransitionTime.Equal(before.LastTransitionTime) {
					t.Errorf("after a restart, Connected is %s %s since %v, want %s %s since %v",
						after.Status, after.Reason, after.LastTransitionTime, before.Status, tc.reason, before.LastTransitionTime)
				}
				if got := reasonsOf(w)[posted:]; len(got) != 0 {
					t.Errorf("a restart posted Events with the reasons %v, want none", got)
				}
			})
		})
	}
}
