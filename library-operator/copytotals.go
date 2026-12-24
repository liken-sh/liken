package main

// The totals of a store: how many rows each replicated table of its main
// copy has. A screen compares its own copy with them, so its browser can
// show how much of the catalog has arrived, and its metrics can show a copy
// that stalled or that lacks rows.
//
// Two containers publish them, each for the agent in its own pod: the
// reporter for the catalog and the progress role for the progress store.
// Only the first copy of a store runs either one, so one process writes
// each topic.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// How long the changes of the tables wait before the rows are counted
// again, so a walk that writes for an hour costs six counts a minute. It
// is also how long totals that are held back wait before the next look at
// the copy.
const totalsDebounce = 10 * time.Second

// storeTotals is the message: one count for each replicated table. A
// reader compares only the tables that its own copy has too, so an older
// or a newer schema on either side changes nothing.
type storeTotals struct {
	Tables map[string]int `json:"tables"`
}

// copyTotals counts one store's main copy and publishes what it finds.
type copyTotals struct {
	topic  string
	tables []string
	// The agent of this pod. Its client has no timeout, because a stream of
	// updates stays open. Each count bounds itself.
	agent *Catalog
	// The catchup container of this pod, and nothing in a store of one copy,
	// which has no peer to catch up with.
	verdict       string
	verdictClient *http.Client
	// A guard of the publisher's own beside the verdict, or nothing.
	whole func() bool
	// Bus.PublishWait. A bus with no connection answers errBusDisconnected
	// at once.
	publish func(ctx context.Context, topic string, payload []byte, retained bool) error
	logf    func(format string, args ...any)
	// The mark that a table changed.
	changed chan struct{}

	mutex sync.Mutex
	// The payload of the last count, and nothing before the first. Each
	// connect to the broker sends it.
	latest []byte
	// Whether the bus's queue had no room for the latest payload.
	owed bool
}

// run counts the tables once, and again after each marked change, until the
// context ends.
//
// A timer looks again in two cases. While the totals are held back there is
// no event to wait for: the verdict is only served on GET /ready, and it
// turns when a quiet minute has passed or when the agent's own counters
// settle, neither of which changes a table. And the bus does not say when a
// full queue has room again.
func (t *copyTotals) run(ctx context.Context) {
	look := t.count
	for {
		var again <-chan time.Time
		if !look(ctx) {
			again = time.After(totalsDebounce)
		}
		select {
		case <-ctx.Done():
			return
		case <-again:
			if look = t.count; t.owes() {
				look = t.send
			}
			continue
		case <-t.changed:
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(totalsDebounce):
		}
		look = t.count
	}
}

// count publishes the totals where they differ from the last ones. The
// answer is false when it has to look again: while the copy may still lack
// rows, and while the bus's queue is full. A low total would
// make every screen look complete, so nothing is published then, and the
// totals that the broker retains stand.
func (t *copyTotals) count(ctx context.Context) bool {
	if t.whole != nil && !t.whole() {
		return false
	}
	// The verdict is read before the count, so the count covers at least
	// the copy that the verdict is about.
	if t.verdict != "" {
		ready, state := readVerdict(ctx, t.verdictClient, t.verdict)
		// NotQuiet is ready because a wait ended, and says nothing of what
		// the copy has.
		if !ready || state == stateNotQuiet {
			return false
		}
	}
	read, cancel := context.WithTimeout(ctx, reportReadTimeout)
	defer cancel()
	tables, err := t.agent.countTables(read, t.tables)
	if err != nil {
		if ctx.Err() == nil {
			t.logf("could not count the rows of the store: %v", err)
		}
		return false
	}

	if !t.keep(tables) {
		return false
	}
	return !t.owes() || t.send(ctx)
}

// keep holds this count as the one to send, where it differs from the last
// one. The answer is false for a count that says nothing.
func (t *copyTotals) keep(tables map[string]int) bool {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	// The only copy of a store has no verdict. When it starts empty, it may
	// have lost its volume. A copy this process saw with rows before is
	// empty because the rows were deleted.
	if t.verdict == "" && t.latest == nil && noRows(tables) {
		return false
	}
	if payload, _ := json.Marshal(storeTotals{Tables: tables}); !bytes.Equal(payload, t.latest) {
		t.latest, t.owed = payload, true
	}
	return true
}

func (t *copyTotals) owes() bool {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	return t.owed
}

// send publishes the last count and waits for room in the bus's queue. The
// answer is false when the queue stayed full. A bus that is away takes
// nothing, and that needs no second try: the next connect sends the last
// count (republish).
func (t *copyTotals) send(ctx context.Context) bool {
	t.mutex.Lock()
	payload := t.latest
	t.mutex.Unlock()
	wait, cancel := context.WithTimeout(ctx, totalsDebounce)
	defer cancel()
	full := errors.Is(t.publish(wait, t.topic, payload, true), context.DeadlineExceeded)
	t.mutex.Lock()
	defer t.mutex.Unlock()
	t.owed = full
	return !full
}

func noRows(tables map[string]int) bool {
	for _, rows := range tables {
		if rows > 0 {
			return false
		}
	}
	return true
}

// republish sends the last count on a new connection. It refills a broker
// that restarted and dropped what it retained, and it sends the count of a
// time when the broker was away.
func (t *copyTotals) republish(bus *Bus) {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	if t.latest != nil && bus.Publish(t.topic, t.latest, true) {
		t.owed = false
	}
}

// countTables counts the rows of each table, in one statement and so in one
// view of the store.
func (c *Catalog) countTables(ctx context.Context, tables []string) (map[string]int, error) {
	counts := make([]string, len(tables))
	for i, table := range tables {
		counts[i] = `SELECT '` + table + `', count(*) FROM ` + table
	}
	held := make(map[string]int, len(tables))
	err := c.stream(ctx, strings.Join(counts, " UNION ALL "), nil, func(cells []any) error {
		if len(cells) < 2 {
			return nil
		}
		table, named := cells[0].(string)
		// A SqliteValue integer arrives as a JSON number.
		rows, counted := cells[1].(float64)
		if named && counted {
			held[table] = int(rows)
		}
		return nil
	})
	return held, err
}

// readVerdict asks a catchup container whether its copy is ready, and in
// which state. A container that does not answer reads as not ready.
func readVerdict(ctx context.Context, client *http.Client, address string) (bool, copyState) {
	ctx, cancel := context.WithTimeout(ctx, verdictReadTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return false, ""
	}
	response, err := client.Do(request)
	if err != nil {
		return false, ""
	}
	defer drain(response.Body)
	// The line starts with the state and a colon (catchupserve.go).
	line, _ := io.ReadAll(io.LimitReader(response.Body, 256))
	state, _, _ := strings.Cut(string(line), ":")
	return response.StatusCode == http.StatusOK, copyState(state)
}
