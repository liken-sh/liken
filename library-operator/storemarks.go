package main

// The marks desk is the boundary between the progress store and the
// pass, in both directions. The store holds no API credential and the
// operator reads no store, so everything the two say to each other
// crosses the bus, retained. The bus handler folds each mark the store
// publishes onto this desk, and the pass reads it: a recorded mark
// releases a Play's finalizer, and a namespace's forgotten answer
// counts toward releasing a Person. The pass publishes back what only the API server can say,
// and only when it changed, so a pass that changed nothing costs
// nothing on the bus.

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"sync"
	"time"
)

// storeMarks holds the newest mark of each kind and the wake the loop
// reads. One mutex covers the two maps, because the bus handler runs
// on the bus reader's goroutine and the pass runs on the loop's.
type storeMarks struct {
	mutex sync.Mutex
	// What the store last wrote for one Play, keyed by namespace and
	// name.
	recorded map[string]playRecorded
	// The namespaces that answered that one person's rows are gone.
	forgotten map[string]map[string]bool
	wake      chan<- struct{}
}

func newStoreMarks(wake chan<- struct{}) *storeMarks {
	return &storeMarks{
		recorded:  map[string]playRecorded{},
		forgotten: map[string]map[string]bool{},
		wake:      wake,
	}
}

// markRecorded folds what the store wrote for one Play. A nil mark
// drops the entry, because an empty retained payload is how the store
// says it holds nothing for that Play any more.
//
// A running Play can report every second without changing whether
// the operator can release it. Once it ends, a new observation or a
// different attempt can supply the proof a deletion was waiting for.
func (m *storeMarks) markRecorded(namespace, name string, recorded *playRecorded) {
	key := libraryKey(namespace, name)
	m.mutex.Lock()
	before, held := m.recorded[key]
	if recorded == nil {
		delete(m.recorded, key)
	} else {
		m.recorded[key] = *recorded
	}
	m.mutex.Unlock()
	switch {
	case recorded == nil && !held:
	case recorded != nil && held && !recorded.Ended && !before.Ended:
	case recorded != nil && held && recorded.Ended && before.Ended &&
		recorded.PlayUID == before.PlayUID && recorded.Attempt == before.Attempt &&
		recorded.PositionVersion == before.PositionVersion:
	default:
		poke(m.wake)
	}
}

// recordedFor answers what the store wrote for one Play, and false
// where it has written nothing. A Play with no mark is one the store
// has not seen, and its finalizer stays on.
func (m *storeMarks) recordedFor(namespace, name string) (playRecorded, bool) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	recorded, held := m.recorded[libraryKey(namespace, name)]
	return recorded, held
}

// goneRecorded answers with the key of every mark whose Play the pass
// did not see, sorted, because the pass is the only reader that holds
// the whole Play list and so the only one that can clear the topics of
// a Play that is gone. The marks stay until dropRecorded, which the
// pass calls once the bus has taken the clears, so a pass whose clears
// the bus did not take finds the same Plays on the next pass.
func (m *storeMarks) goneRecorded(live map[string]bool) []string {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	keys := []string{}
	for key := range m.recorded {
		if !live[key] {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return keys
}

// dropRecorded forgets one Play, which the pass does once it has
// released that Play and cleared its topics.
func (m *storeMarks) dropRecorded(namespace, name string) {
	m.mutex.Lock()
	delete(m.recorded, libraryKey(namespace, name))
	m.mutex.Unlock()
}

// markForgotten folds one namespace's answer about one person. False
// drops the answer, because the operator clears these topics itself and
// its own clear comes back to it.
func (m *storeMarks) markForgotten(person, namespace string, forgotten bool) {
	m.mutex.Lock()
	if !forgotten {
		delete(m.forgotten[person], namespace)
	} else {
		if m.forgotten[person] == nil {
			m.forgotten[person] = map[string]bool{}
		}
		m.forgotten[person][namespace] = true
	}
	m.mutex.Unlock()
	poke(m.wake)
}

// forgottenBy answers the namespaces that have dropped one person's
// rows, as a copy, so the pass reads it without the lock.
func (m *storeMarks) forgottenBy(person string) map[string]bool {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	return maps.Clone(m.forgotten[person])
}

// dropForgotten forgets one person, which the pass does once it has
// released that Person and cleared the topics.
func (m *storeMarks) dropForgotten(person string) {
	m.mutex.Lock()
	delete(m.forgotten, person)
	m.mutex.Unlock()
}

// foldMark decodes one retained mark and hands it to the fold. An empty
// payload is how a retained topic is cleared, so it folds nothing and
// the desk drops the entry, and a payload that does not decode is
// reported and folded nowhere. The report names the mark by about and not
// by its topic, because a Play's topic carries the Play's name, which the
// API server mints from the title.
func foldMark[T any](about string, payload []byte, fold func(*T)) {
	if len(payload) == 0 {
		fold(nil)
		return
	}
	mark := new(T)
	if err := json.Unmarshal(payload, mark); err != nil {
		fmt.Fprintf(os.Stderr, "reading %s: %v\n", about, err)
		return
	}
	fold(mark)
}

// publishMark publishes one retained payload, and only where it differs
// from what this operator last put on the topic, so a pass that changed
// nothing costs nothing on the bus. The map it compares against is the
// pass's own, read and written on the loop's goroutine alone.
func (o *operator) publishMark(topic string, mark any) {
	payload, err := json.Marshal(mark)
	if err != nil {
		fmt.Fprintf(os.Stderr, "could not encode a mark: %v\n", err)
		return
	}
	if held, standing := o.published[topic]; standing && held == string(payload) {
		return
	}
	// The map records a payload only when the bus queued it. The bus drops
	// a frame while it is disconnected and when its write queue is full,
	// and a payload recorded after a drop would be skipped on every later
	// pass, so the broker would never hold it. An unrecorded payload goes
	// out on the next pass, which the backstop tick runs at the latest.
	if o.bus.Publish(topic, payload, true) {
		o.published[topic] = string(payload)
		delete(o.unsent, topic)
	}
}

// onBusConnect runs on the bus goroutine each time a session reaches a
// CONNACK, the first one included, and wakes the pass to publish the
// marks again. The bus runs with persistence off, so a broker that
// restarted holds none of them. Without this, a progress pod or a
// reporter that subscribes later reads no mark until the object behind it
// changes or the operator restarts.
func (o *operator) onBusConnect(*Bus) {
	o.busConnected.Store(true)
	poke(o.wake)
}

// republishMarks publishes each mark in published again, word for word.
// A forget ask keeps the time it was first made, so a store reads the
// same ask and not a new one. A connect marks every topic in published
// as unsent, and the topics go out in sorted order so the frames are the
// same on every connect.
//
// A connect sends the marks in one burst, which can fill the bus's write
// queue. The pass stops at the first mark the bus drops, and the next
// pass resumes from it, so a set of marks larger than the queue reaches
// the broker over several passes, each of which the writer drains.
func (o *operator) republishMarks() {
	if o.busConnected.Swap(false) {
		for topic := range o.published {
			o.unsent[topic] = struct{}{}
		}
	}
	for _, topic := range slices.Sorted(maps.Keys(o.unsent)) {
		if !o.bus.Publish(topic, []byte(o.published[topic]), true) {
			return
		}
		delete(o.unsent, topic)
	}
}

// publishStanding publishes a retained payload only where this operator
// has put none on the topic. It is for a payload that carries the time
// of the ask: a republish on every pass would rewrite the ask with a
// later time and say nothing new.
func (o *operator) publishStanding(topic string, mark any) {
	if _, standing := o.published[topic]; standing {
		return
	}
	o.publishMark(topic, mark)
}

// How long one clear waits for room in the bus's write queue. A broker
// that reads again within this time takes the clear in the same pass,
// and a broker that does not leaves the object for the next pass.
const clearWait = 5 * time.Second

// clearTopic drops a retained message with an empty payload, which is
// how MQTT clears one, so a store that subscribes later reads nothing
// for a Play or a person that is gone.
//
// The clear waits for room in the bus's write queue, and the answer is
// an error when the bus did not take it. A caller clears the topics of
// an object before it releases the object's finalizer, and holds the
// object on an error, so the next pass clears again. After the release
// no pass reads the object, and nothing would publish a dropped clear
// again.
func (o *operator) clearTopic(ctx context.Context, topic string) error {
	ctx, done := context.WithTimeout(ctx, clearWait)
	defer done()
	if err := o.bus.PublishWait(ctx, topic, nil, true); err != nil {
		return fmt.Errorf("clearing %s: %w", topic, err)
	}
	delete(o.published, topic)
	delete(o.unsent, topic)
	return nil
}

// clearTopics clears each topic in turn and stops at the first one that
// the bus did not take.
func (o *operator) clearTopics(ctx context.Context, topics ...string) error {
	for _, topic := range topics {
		if err := o.clearTopic(ctx, topic); err != nil {
			return err
		}
	}
	return nil
}
