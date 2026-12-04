package main

import "testing"

// Each topic line is one line of Mosquitto's configuration. topicLine
// refuses what the CRD refuses, for an object that skipped the CRD's
// validation.
func TestTopicLineWritesMosquittosTopicLine(t *testing.T) {
	cases := []struct {
		name    string
		topic   bridgeTopic
		want    string
		wantErr bool
	}{
		{"no direction or QoS", bridgeTopic{Pattern: "#"}, `topic # out 0 "" ""`, false},
		{"both ways at QoS 2", bridgeTopic{Pattern: "a/+/b", Direction: directionBoth, QoS: new(int32(2)), LocalPrefix: "l/", RemotePrefix: "r/"},
			"topic a/+/b both 2 l/ r/", false},
		{"in", bridgeTopic{Pattern: "a", Direction: directionIn}, `topic a in 0 "" ""`, false},
		{"an empty pattern", bridgeTopic{}, "", true},
		{"a # inside a level", bridgeTopic{Pattern: "a#"}, "", true},
		{"a # before the last level", bridgeTopic{Pattern: "#/a"}, "", true},
		{"a + inside a level", bridgeTopic{Pattern: "a+/b"}, "", true},
		{"a direction of out", bridgeTopic{Pattern: "a", Direction: "out"}, "", true},
		{"a QoS of 3", bridgeTopic{Pattern: "a", QoS: new(int32(3))}, "", true},
		{"a negative QoS", bridgeTopic{Pattern: "a", QoS: new(int32(-1))}, "", true},
		{"a # in a prefix", bridgeTopic{Pattern: "a", RemotePrefix: "#"}, "", true},
		{"a tab in a prefix", bridgeTopic{Pattern: "a", LocalPrefix: "l\t"}, "", true},
		{"out of $SYS", bridgeTopic{Pattern: "$SYS/broker/#", RemotePrefix: "house/"}, `topic $SYS/broker/# out 0 "" house/`, false},
		{"in to $SYS", bridgeTopic{Pattern: "$SYS/broker/bridges/+/state", Direction: directionIn}, "", true},
		{"both ways under a prefix of $SYS", bridgeTopic{Pattern: "#", Direction: directionBoth, LocalPrefix: "$SYS/"}, "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := topicLine(c.topic)
			if got != c.want || (err != nil) != c.wantErr {
				t.Errorf("topicLine = %q, %v, want %q, an error: %t", got, err, c.want, c.wantErr)
			}
		})
	}
}
