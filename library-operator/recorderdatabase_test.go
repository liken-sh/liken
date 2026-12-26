package main

// What these tests prove: the recorder takes no message before it has a store
// that has caught up, and none while a claim of an earlier release can have the
// only copy of the watch history.

import (
	"context"
	"errors"
	"io"
	"testing"
	"testing/synctest"
	"time"
)

// startRecorder runs a recorder on a broker until the test ends.
func startRecorder(t *testing.T, broker *retainBroker, waitsForImport bool, open func(ctx context.Context) (storeCopy, error)) {
	t.Helper()
	database := &progressDatabase{name: "house-progress", waitsForImport: waitsForImport, open: open}
	role := newProgressOn("house", defaultTopicBase, defaultMediaTopicBase, database, io.Discard)
	role.bus = newBus(testBusAddress, "recorder",
		&busWill{Topic: role.availabilityTopic, Payload: []byte(availabilityOffline), Retained: true},
		role.onConnect, role.onMessage)
	role.bus.dial = broker.dial
	stopped, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		role.serve(stopped)
	}()
	t.Cleanup(func() {
		stop()
		<-done
	})
}

func retained(broker *retainBroker, topic string) string {
	payload, _ := broker.retainedOn(topic)
	return string(payload)
}

func playsIn(t *testing.T, store storeCopy, play string) int {
	t.Helper()
	return len(answered(t, store, statement{sql: `SELECT play FROM plays WHERE play = ?`, params: []any{play}}))
}

const importedPlay = `INSERT INTO plays (play) VALUES ('metropolis')`

// The recorder starts at once in a new installation, and where the history is
// there already.
func TestTheRecorderStartsAtOnce(t *testing.T) {
	cases := []struct {
		name     string
		oldClaim bool
		plays    []statement
	}{
		{name: "no claim of an earlier release"},
		{name: "a claim of an earlier release and a history", oldClaim: true, plays: []statement{{sql: importedPlay}}},
	}
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				store, broker := memoryOver(newSQLiteProgress(t)), newRetainBroker(t)
				for _, play := range each.plays {
					wrote(t, store, play)
				}

				startRecorder(t, broker, each.oldClaim, func(context.Context) (storeCopy, error) { return store, nil })
				time.Sleep(time.Second)

				if got := retained(broker, progressAvailabilityTopic(defaultTopicBase, "house")); got != availabilityOnline {
					t.Errorf("the recorder is %q, want %q", got, availabilityOnline)
				}
				if got, want := retained(broker, progressStoreTopic(defaultTopicBase, "house")), `{"database":"house-progress","waitsForImport":false}`; got != want {
					t.Errorf("the report is %s, want %s", got, want)
				}
			})
		})
	}
}

// A mark that a person makes before the import stays on the broker, and the
// recorder writes it into the imported history.
func TestTheRecorderTakesNoMessageBeforeTheImport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store, broker := memoryOver(newSQLiteProgress(t)), newRetainBroker(t)
		startRecorder(t, broker, true, func(context.Context) (storeCopy, error) { return store, nil })
		time.Sleep(time.Second)
		operator := operatorBusOnABroker(t, broker)
		synctest.Wait()
		mark := playMarkTopic(defaultTopicBase, "house", "press-1")
		operator.Publish(mark, markPayload(t, markWatched, 0, 0), true)
		time.Sleep(time.Minute)

		if playsIn(t, store, "press-1") != 0 || retained(broker, mark) == "" {
			t.Fatal("the recorder took a message before the import")
		}
		if got := retained(broker, progressAvailabilityTopic(defaultTopicBase, "house")); got == availabilityOnline {
			t.Error("the recorder says that it is online before the import")
		}
		waits := `{"database":"house-progress","waitsForImport":true}`
		if got := retained(broker, progressStoreTopic(defaultTopicBase, "house")); got != waits {
			t.Errorf("before the import the report is %s, want %s", got, waits)
		}

		// A broker that lost its messages gets the report again.
		broker.restart()
		time.Sleep(time.Minute)
		if got := retained(broker, progressStoreTopic(defaultTopicBase, "house")); got != waits {
			t.Errorf("after the broker's restart the report is %q, want %s", got, waits)
		}
		operator.Publish(mark, markPayload(t, markWatched, 0, 0), true)
		synctest.Wait()

		wrote(t, store, statement{sql: importedPlay})
		time.Sleep(5 * time.Second)

		if playsIn(t, store, "press-1") != 1 {
			t.Error("the mark was not recorded after the import")
		}
		if got := retained(broker, progressAvailabilityTopic(defaultTopicBase, "house")); got != availabilityOnline {
			t.Errorf("after the import the recorder is %q, want %q", got, availabilityOnline)
		}
		if got, want := retained(broker, progressStoreTopic(defaultTopicBase, "house")), `{"database":"house-progress","waitsForImport":false}`; got != want {
			t.Errorf("after the import the report is %s, want %s", got, want)
		}
	})
}

// A copy that is behind can lack the history and the newest positions, so the
// recorder says nothing yet.
func TestTheRecorderWaitsForACopyThatIsBehind(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store, broker := memoryOver(newSQLiteProgress(t)), newRetainBroker(t)
		tries := 0
		startRecorder(t, broker, false, func(context.Context) (storeCopy, error) {
			if tries++; tries == 1 {
				// As openStoreFile answers it: an interface that is not nil.
				return (*storeFile)(nil), errors.New("no file yet")
			}
			return &behindFor{storeCopy: store, times: 2}, nil
		})
		time.Sleep(3*databaseRetry - time.Second)
		if got := retained(broker, progressStoreTopic(defaultTopicBase, "house")); got != "" {
			t.Errorf("a recorder that is behind reports %s", got)
		}
		time.Sleep(databaseRetry)
		if got := retained(broker, progressAvailabilityTopic(defaultTopicBase, "house")); got != availabilityOnline {
			t.Errorf("the recorder is %q once its copy has caught up, want %q", got, availabilityOnline)
		}
	})
}

type behindFor struct {
	storeCopy
	times int
}

func (b *behindFor) catchUp(ctx context.Context) (cursor, error) {
	if b.times--; b.times >= 0 {
		return cursor{}, errors.New("no other machine answers")
	}
	return b.storeCopy.catchUp(ctx)
}
