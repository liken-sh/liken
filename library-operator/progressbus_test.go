package main

// What these tests hold still: what the operator reads from the name of a
// topic. TestTheProgressMessagesAreTheSharedOnes has the names themselves.

import "testing"

// The parser reads the kind off the topic that the helper built.
func TestParsePlayTopicNamesThePlayAndTheKind(t *testing.T) {
	base := defaultTopicBase
	cases := []struct {
		name      string
		topic     string
		namespace string
		play      string
		kind      string
		ok        bool
	}{
		{
			name:      "a recorded topic",
			topic:     playRecordedTopic(base, "house", "play-2"),
			namespace: "house",
			play:      "play-2",
			kind:      playRecordedKind,
			ok:        true,
		},
		{
			name:      "an audience topic",
			topic:     playAudienceTopic(base, "attic", "play-1"),
			namespace: "attic",
			play:      "play-1",
			kind:      playAudienceKind,
			ok:        true,
		},
		{name: "a topic under another base", topic: "other/plays/house/play-1/outside"},
		{name: "a topic of another branch", topic: base + "/people/person-a/forget"},
		{name: "a plays topic missing its kind", topic: base + "/plays/house/play-1"},
		{name: "a plays topic with a level too many", topic: base + "/plays/house/play-1/outside/extra"},
		{name: "an empty namespace", topic: base + "/plays//play-1/outside"},
		{name: "an empty name", topic: base + "/plays/house//outside"},
		{name: "an empty kind", topic: base + "/plays/house/play-1/"},
	}
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			namespace, play, kind, ok := parsePlayTopic(base, each.topic)
			if ok != each.ok {
				t.Fatalf("ok = %v, want %v", ok, each.ok)
			}
			if namespace != each.namespace || play != each.play || kind != each.kind {
				t.Errorf("parsed (%q, %q, %q), want (%q, %q, %q)",
					namespace, play, kind, each.namespace, each.play, each.kind)
			}
		})
	}
}

// A person is cluster-scoped, so a forget request names no namespace and an
// answer names one.
func TestParsePersonTopicNamesThePersonAndTheKind(t *testing.T) {
	base := defaultTopicBase
	cases := []struct {
		name      string
		topic     string
		person    string
		kind      string
		namespace string
		ok        bool
	}{
		{
			name:   "a forget request",
			topic:  personForgetTopic(base, "person-b"),
			person: "person-b",
			kind:   personForgetKind,
			ok:     true,
		},
		{
			name:      "one namespace's answer",
			topic:     personForgottenTopic(base, "person-b", "house"),
			person:    "person-b",
			kind:      personForgottenKind,
			namespace: "house",
			ok:        true,
		},
		{name: "a topic under another base", topic: "other/people/person-b/forget"},
		{name: "a plays topic", topic: playFinalTopic(base, "house", "play-1")},
		{name: "a people topic with a kind this operator does not read", topic: base + "/people/person-b/watched"},
		{name: "an answer with no namespace", topic: base + "/people/person-b/forgotten"},
		{name: "an empty person", topic: base + "/people//forget"},
	}
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			person, kind, namespace, ok := parsePersonTopic(base, each.topic)
			if ok != each.ok {
				t.Fatalf("ok = %v, want %v", ok, each.ok)
			}
			if person != each.person || kind != each.kind || namespace != each.namespace {
				t.Errorf("parsed (%q, %q, %q), want (%q, %q, %q)",
					person, kind, namespace, each.person, each.kind, each.namespace)
			}
		})
	}
}
