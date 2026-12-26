package main

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// recorderOnDatabase runs a recorder on a new Database until the test ends.
func recorderOnDatabase(t *testing.T, broker *retainBroker, open func(ctx context.Context) (storeCopy, error)) {
	t.Helper()
	role := newProgressOn("house", defaultTopicBase, defaultMediaTopicBase, &progressStore{}, io.Discard)
	role.recording.Store(false)
	role.database = &progressDatabase{name: "progress", open: open}
	role.bus = newBus(testBusAddress, "recorder",
		&busWill{Topic: role.availabilityTopic, Payload: []byte(availabilityOffline), Retained: true},
		role.onConnect, role.onMessage)
	role.bus.dial = broker.dial
	stopped, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		role.serveDatabase(stopped)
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

// marks answers how many of the plays are the mark of the tests.
func marksIn(t *testing.T, store storeCopy) int {
	t.Helper()
	return len(answered(t, store, statement{sql: `SELECT play FROM plays WHERE play = 'press-1'`}))
}

// A press while the import runs stays on the broker, and the recorder writes it
// into the imported history.
func TestTheRecorderTakesNoMessageBeforeTheImport(t *testing.T) {
	source := corrosionCopy(t, "united")
	synctest.Test(t, func(t *testing.T) {
		move, broker := newMoving(t, source), newRetainBroker(t)
		recorderOnDatabase(t, broker, func(context.Context) (storeCopy, error) { return move.held, nil })
		time.Sleep(time.Second)
		operator := operatorBusOnABroker(t, broker)
		synctest.Wait()
		mark := playMarkTopic(defaultTopicBase, "house", "press-1")
		operator.Publish(mark, markPayload(t, markWatched, 0, 0), true)
		time.Sleep(time.Minute)

		if !move.empty(t) || retained(broker, mark) == "" {
			t.Fatal("the recorder took a message before the import")
		}
		if got := retained(broker, progressAvailabilityTopic(defaultTopicBase, "house")); got == availabilityOnline {
			t.Error("the recorder says that it is online before the import")
		}
		if got, want := retained(broker, progressStoreTopic(defaultTopicBase, "house")), `{"database":"progress","imported":false}`; got != want {
			t.Errorf("before the import the report is %s, want %s", got, want)
		}

		// The condition would say that the recorder is not ready.
		broker.restart()
		time.Sleep(time.Minute)
		if got := retained(broker, progressStoreTopic(defaultTopicBase, "house")); got == "" {
			t.Error("a broker that lost its messages does not get the report again")
		}
		operator.Publish(mark, markPayload(t, markWatched, 0, 0), true)
		synctest.Wait()

		if err := move.run(t.Context()); err != nil {
			t.Fatal(err)
		}
		move.agent.Changed()
		time.Sleep(5 * time.Second)

		if marksIn(t, move.store) != 1 {
			t.Error("the press of the pause was not recorded after the import")
		}
		if got := retained(broker, progressAvailabilityTopic(defaultTopicBase, "house")); got != availabilityOnline {
			t.Errorf("after the import the recorder is %q, want %q", got, availabilityOnline)
		}
		if got, want := retained(broker, progressStoreTopic(defaultTopicBase, "house")), `{"database":"progress","imported":true}`; got != want {
			t.Errorf("after the import the report is %s, want %s", got, want)
		}
	})
}

// A copy that is behind can lack the import, and it can lack the newest
// positions. The recorder says nothing of it, so the screens stay as they are.
func TestTheRecorderWaitsForACopyThatIsBehind(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		move, broker := newMoving(t, ""), newRetainBroker(t)
		wrote(t, move.store, statement{sql: `INSERT INTO plays (play) VALUES ('metropolis')`})
		tries := 0
		recorderOnDatabase(t, broker, func(context.Context) (storeCopy, error) {
			if tries++; tries == 1 {
				// As openStoreFile answers it: an interface that is not nil.
				return (*storeFile)(nil), errors.New("no file yet")
			}
			return &behindFor{storeCopy: move.store, times: 2}, nil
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

func TestARecorderWithoutADatabaseIsAsBefore(t *testing.T) {
	log := &strings.Builder{}
	if role := newProgress(log); role.database != nil || !role.recording.Load() || !strings.Contains(log.String(), defaultProgressAPI) {
		t.Errorf("the recorder is not on Corrosion: %s", log)
	}
	t.Setenv(progressDatabaseVariable, t.TempDir())
	if role := newProgress(log); role.database == nil || role.recording.Load() {
		t.Error("the recorder is not on the Database that its environment names")
	}
}
