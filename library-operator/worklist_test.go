package main

import (
	"fmt"
	"testing"
)

// A work list on the broker: published by one session, read back one index
// at a time by others, and cleared.

// The list of the series Library's appearances after the Job series-walk-1.
var testWorkList = workList{namespace: "house", library: "series", fact: factAppearances, run: "series-walk-1"}

// The broker retains a list of three videos that a library Job published.
func retainList(broker *retainBroker, list workList) {
	for index := range 3 {
		broker.retain(list.itemTopic(defaultTopicBase, index), []byte(`{"path":"Quiet Field/Quiet Field.mkv"}`))
	}
	broker.retain(list.countTopic(defaultTopicBase), []byte("3"))
}

// A clear leaves nothing of the list on the broker.
func TestAClearRemovesEveryTopicOfTheList(t *testing.T) {
	broker := newRetainBroker(t)
	retainList(broker, testWorkList)

	if err := clearWorkList(testSession(t, broker), defaultTopicBase, testWorkList, 3); err != nil {
		t.Fatal(err)
	}

	if held := broker.retainedUnder(testWorkList.prefix(defaultTopicBase)); len(held) != 0 {
		t.Errorf("the broker still holds %v", held)
	}
}

// A session whose connection is gone fails the clear of a list with the bus's
// error, so the pass keeps the list and clears it again.
func TestAClearOnALostConnectionFails(t *testing.T) {
	for _, count := range []int{0, 3} {
		t.Run(fmt.Sprintf("a list of %d videos", count), func(t *testing.T) {
			session := testSession(t, newRetainBroker(t))
			session.close()

			if err := clearWorkList(session, defaultTopicBase, testWorkList, count); err == nil {
				t.Error("the clear succeeded on a closed connection, want the bus's error")
			}
		})
	}
}
