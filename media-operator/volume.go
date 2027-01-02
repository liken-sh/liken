package main

// The operator publishes each Player's level on the Player's volume topic
// as {"level": 0.63, "muted": false}, where level is a fraction of the
// device's range (volumeengine.go). When an external device draws its own
// overlay on the TV, the payload also has "indicator": "receiver". The
// playback pod's command sidecar reads the topic and sends each level to
// the display, which draws the indicator.

import "encoding/json"

// parseRelayLevel decodes one message from the topic, or returns false.
// It clamps the level to 0 through 1, so a message from another program
// cannot draw a bar past either end.
func parseRelayLevel(payload []byte) (relayLevel, bool) {
	var level relayLevel
	if err := json.Unmarshal(payload, &level); err != nil {
		return relayLevel{}, false
	}
	level.Level = min(max(level.Level, 0), 1)
	return level, true
}
