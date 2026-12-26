package main

// What these tests prove: what the progress role and its store do when
// a message is not what it says and when the store refuses. Nothing here stops the role, because the next
// report repeats the position and the operator's final closes the gap.

import (
	"strings"
	"testing"
)

// refusingProgress is one role whose store refuses every write and every read,
// so a test drives the failure each handler answers.
func refusingProgress(*testing.T) (*progress, *strings.Builder) {
	logged := &strings.Builder{}
	return progressOver(&stubCopy{
		write: func([]statement) (int, error) { return 0, errRefused },
		read:  func(statement) ([][]any, error) { return nil, errRefused },
	}, logged), logged
}

// Each message the store refuses leaves a line in the pod log and stops
// there, because the writes that follow it would name a row the store
// does not hold.
func TestARefusedWriteIsLoggedAndDropped(t *testing.T) {
	cases := []struct {
		name    string
		topic   string
		payload string
		says    string
	}{
		{
			name:    "a position",
			topic:   mediaPlayStatusTopic("house", "play-1"),
			payload: `{"item":0,"position":"0:01:00","duration":"1:00:00"}`,
			says:    "could not record the position",
		},
		{
			name:    "an audience",
			topic:   playAudienceTopic(defaultTopicBase, "house", "play-1"),
			payload: `{"player":"living-room"}`,
			says:    "could not record the audience",
		},
		{
			name:    "a final status",
			topic:   playFinalTopic(defaultTopicBase, "house", "play-1"),
			payload: `{"phase":"Finished","position":"1:00:00"}`,
			says:    "could not record the final status",
		},
		{
			name:    "an outside play",
			topic:   playOutsideTopic(defaultTopicBase, "house", "play-1"),
			payload: `{"player":"jellyfin","position":10,"at":1757300000}`,
			says:    "could not record the outside play",
		},
		{
			name:    "a forget request",
			topic:   personForgetTopic(defaultTopicBase, "person-b"),
			payload: `{"at":"2026-09-06T21:00:00Z"}`,
			says:    "could not forget person-b",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			role, logged := refusingProgress(t)

			role.onMessage(testCase.topic, []byte(testCase.payload))

			if !strings.Contains(logged.String(), testCase.says) {
				t.Errorf("log = %q, want %q", logged.String(), testCase.says)
			}
		})
	}
}

// A payload that is not the message its topic names leaves a line in
// the log and writes nothing, so one bad publish costs one message.
func TestAMessageOfTheWrongShapeWritesNothing(t *testing.T) {
	cases := []struct {
		name  string
		topic string
		says  string
	}{
		{name: "a position", topic: mediaPlayStatusTopic("house", "play-1"), says: "reads as no report"},
		{name: "an audience", topic: playAudienceTopic(defaultTopicBase, "house", "play-1"),
			says: "reads as no audience"},
		{name: "a final status", topic: playFinalTopic(defaultTopicBase, "house", "play-1"),
			says: "reads as no status"},
		{name: "an outside play", topic: playOutsideTopic(defaultTopicBase, "house", "play-1"),
			says: "reads as no play"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			role, db := recordingProgress(t)
			var logged strings.Builder
			role.log = &logged

			role.onMessage(testCase.topic, []byte("not a message"))

			if heldPlay(t, db, "play-1").Play != "" {
				t.Error("the role wrote a row from a payload it could not read")
			}
			if !strings.Contains(logged.String(), testCase.says) {
				t.Errorf("log = %q, want %q", logged.String(), testCase.says)
			}
		})
	}
}

// A topic the role does not record from writes nothing, so a broker
// that delivers more than the role asked for costs it nothing.
func TestAMessageOnAnotherTopicWritesNothing(t *testing.T) {
	cases := []struct {
		name  string
		topic string
	}{
		{name: "another namespace's audience", topic: playAudienceTopic(defaultTopicBase, "loft", "play-1")},
		{name: "another operator's tree", topic: "liken/somewhere/plays/house/play-1/audience"},
		{name: "a play recorded message", topic: playRecordedTopic(defaultTopicBase, "house", "play-1")},
		{name: "a person forgotten message", topic: personForgottenTopic(defaultTopicBase, "person-b", "house")},
		{name: "a media availability report", topic: defaultMediaTopicBase + "/plays/house/play-1/availability"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			role, db := recordingProgress(t)

			role.onMessage(testCase.topic, []byte(`{"player":"living-room","item":1}`))

			if heldPlay(t, db, "play-1").Play != "" {
				t.Errorf("the role recorded a row from %q", testCase.topic)
			}
		})
	}
}

// The media topic base is media-operator's own default until this
// operator's Deployment names another.
func TestTheMediaTopicBaseFallsBackToTheDefault(t *testing.T) {
	cases := []struct {
		name   string
		stated string
		want   string
	}{
		{name: "unset", stated: "", want: defaultMediaTopicBase},
		{name: "a cluster that moved the tree", stated: "attic/media", want: "attic/media"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := mediaTopicBaseOf(testCase.stated); got != testCase.want {
				t.Errorf("mediaTopicBaseOf(%q) = %q, want %q", testCase.stated, got, testCase.want)
			}
		})
	}
}

// A role built with no log writes nowhere rather than failing, and a
// negative position writes back as the start.
func TestTheRoleWithNoLogAndTheNegativePosition(t *testing.T) {
	(&progress{}).logf("nothing reads this")

	if got := formatPosition(-5); got != "0:00:00" {
		t.Errorf("formatPosition(-5) = %q, want the start", got)
	}
}

// The operator reaches every namespace's progress role through one
// filter, the way it reaches every reporter.
func TestTheProgressAvailabilityFilterReachesEveryNamespace(t *testing.T) {
	filter := progressAvailabilityFilter(defaultTopicBase)

	if filter != defaultTopicBase+"/progress/+/availability" {
		t.Errorf("filter = %q, want the wildcard over the namespace", filter)
	}
	if topic := progressAvailabilityTopic(defaultTopicBase, "house"); !strings.HasPrefix(topic,
		strings.TrimSuffix(filter, "+/availability")) {
		t.Errorf("the topic %q is not under the filter %q", topic, filter)
	}
}
