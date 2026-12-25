package main

// corrosionagent.go is a storeCopy over HTTP: the loopback API of the
// Corrosion agent in the same pod, which keeps the copy. Nothing writes the
// file of the copy outside the agent, because a write outside it corrupts
// the CRDT clocks.

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

// The paths of the agent's API. The update path has one more element, the
// name of a replicated table.
const (
	transactionsPath  = "/v1/transactions"
	queriesPath       = "/v1/queries"
	subscriptionsPath = "/v1/subscriptions"
	updatesPath       = "/v1/updates/"
)

// queryReadLimit bounds the buffer the streaming reader grows for one
// event line, so a single event cannot grow the reader without end.
const queryReadLimit = 1 << 20

// corrosionAgent is one agent: the address of its API, bound to loopback in
// the pod, and how an error names the store that it keeps.
type corrosionAgent struct {
	store string
	base  string
	http  *http.Client
}

var _ storeCopy = (*corrosionAgent)(nil)

// Corrosion has no request for this. A Job finds out by itself, from the run
// that the Library's last report names and from the agent's metrics
// (awaitSyncedCopy).
func (a *corrosionAgent) catchUp(context.Context) (cursor, error) {
	return cursor{}, fmt.Errorf("whether this copy of %s has caught up: %w", a.store, errCannotTell)
}

// Corrosion has no request for this either. A Job writes the name of its
// write into its runs row and waits until a catalog pod confirms that row
// (handOff). The recorder clears a mark only while the agent has a peer
// (peersAlive), which proves nothing of the write.
func (a *corrosionAgent) waitDurable(context.Context, writeMade, func(storeRow) bool) error {
	return fmt.Errorf("whether a write to %s is on another machine: %w", a.store, errCannotTell)
}

// transactionResponse is the agent's answer: one result per statement, each
// with the rows it changed or the error that stopped it.
//
// Version is the db version this write left on the writing agent,
// and null where the write changed nothing. ActorID is that agent's own
// id. Together they name the write a standing copy has to hold, which is
// how a Job proves its rows landed.
type transactionResponse struct {
	Results []transactionResult `json:"results"`
	Version *int64              `json:"version"`
	ActorID string              `json:"actor_id"`
}

type transactionResult struct {
	RowsAffected int    `json:"rows_affected"`
	Error        string `json:"error"`
}

// apply sends the statements as a JSON array of [sql, [params...]] entries and
// reads the count applied. A non-2xx status or a per-statement error is a
// failure the caller sees.
func (a *corrosionAgent) apply(ctx context.Context, statements []statement) (writeMade, error) {
	body := make([]any, len(statements))
	for i, s := range statements {
		params := s.params
		if params == nil {
			params = []any{}
		}
		body[i] = []any{s.sql, params}
	}
	act := a.store + " transaction"
	resp, err := a.post(ctx, a.http, act, transactionsPath, body)
	if err != nil {
		return writeMade{}, err
	}
	defer drain(resp.Body)

	var result transactionResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return writeMade{}, fmt.Errorf("%s: decoding response: %w", act, err)
	}
	// One result per statement is the contract, so a short answer is a
	// failure and never a batch that applied.
	if len(result.Results) != len(statements) {
		return writeMade{}, fmt.Errorf("%s: %d results for %d statements",
			act, len(result.Results), len(statements))
	}
	made := writeMade{actor: result.ActorID}
	if result.Version != nil {
		// An agent counts one version for each transaction that changed a row.
		made.after, made.version = *result.Version-1, *result.Version
	}
	for _, r := range result.Results {
		if r.Error != "" {
			return made, fmt.Errorf("%s: %s", act, r.Error)
		}
		made.applied += r.RowsAffected
	}
	return made, nil
}

// query reads the answer line by line, so it holds one event at a time and
// never buffers the whole result. Corrosion gives a read no cursor.
func (a *corrosionAgent) query(ctx context.Context, read statement,
	columns func(names []string), row func(cells []any) error) (cursor, error) {
	act := a.store + " query"
	resp, err := a.post(ctx, a.http, act, queriesPath, wireStatement(read))
	if err != nil {
		return cursor{}, err
	}
	defer drain(resp.Body)

	// An agent ends each whole answer with this event. An answer without it can
	// end between two rows, and would read as one with fewer rows.
	whole := false
	err = eachLine(resp.Body, func(line []byte) error {
		if columns != nil {
			if names, held := decodeColumnsEvent(line); held {
				columns(names)
				return nil
			}
		}
		cells, isError, message, err := decodeQueryEvent(line)
		if err != nil {
			return fmt.Errorf("%s: %w", act, err)
		}
		if isError {
			return fmt.Errorf("%s: %s", act, message)
		}
		if cells == nil {
			whole = whole || isEndOfQuery(line)
			return nil
		}
		return row(cells)
	})
	if err == nil && !whole {
		err = fmt.Errorf("%s: the answer stopped before its end", act)
	}
	return cursor{}, err
}

func isEndOfQuery(line []byte) bool {
	var event map[string]json.RawMessage
	if err := json.Unmarshal(line, &event); err != nil {
		return false
	}
	_, held := event[subscriptionEnd]
	return held
}

// The event a table's update stream sends for every row that changed.
// An insert arrives as an update, and a delete as a delete.
const updateNotify = "notify"

// follow opens the update stream of the table. Its events carry the row's
// primary key and never its library. The stream starts at the moment it
// opens, so what changed before that is not in it.
//
// The stream stays open for the life of the container, so it takes a client
// with no timeout, over the same transport.
func (a *corrosionAgent) follow(ctx context.Context, table string, _ cursor, opened, changed func()) error {
	act := a.store + " updates of " + table
	resp, err := a.post(ctx, &http.Client{Transport: a.http.Transport}, act, updatesPath+table, nil)
	if err != nil {
		return err
	}
	defer drain(resp.Body)
	opened()

	return eachLine(resp.Body, func(line []byte) error {
		var event map[string]json.RawMessage
		if err := json.Unmarshal(line, &event); err != nil {
			return err
		}
		if raw, held := event[subscriptionError]; held {
			var message string
			_ = json.Unmarshal(raw, &message)
			return fmt.Errorf("%s: %s", act, message)
		}
		if _, held := event[updateNotify]; held {
			changed()
		}
		return nil
	})
}

// subscribe opens a subscription. The agent's matcher prepends the primary
// key to the projection, so a reader that counts cells would read the wrong
// one. A client with a timeout ends the stream at it, and the caller opens
// the next one.
func (a *corrosionAgent) subscribe(ctx context.Context, read statement,
	ready func(), row func(columns []string, cells []any, deleted bool)) error {
	act := a.store + " subscription"
	resp, err := a.post(ctx, a.http, act, subscriptionsPath, wireStatement(read))
	if err != nil {
		return err
	}
	defer drain(resp.Body)

	var columns []string
	return eachLine(resp.Body, func(line []byte) error {
		event, err := decodeSubscriptionEvent(line)
		if err != nil {
			return err
		}
		switch event.kind {
		case subscriptionColumns:
			columns = event.columns
		case subscriptionRow:
			row(columns, event.cells, false)
		case subscriptionDelete:
			row(columns, event.cells, true)
		case subscriptionEnd:
			ready()
		case subscriptionError:
			return fmt.Errorf("%s: %s", act, event.message)
		}
		return nil
	})
}

// wireStatement is a read as the agent takes it: the SQL alone, or with its
// parameters as [sql, [params...]]. The agent refuses a null in the place of
// the parameters.
func wireStatement(read statement) any {
	if len(read.params) == 0 {
		return read.sql
	}
	return []any{read.sql, read.params}
}

// post sends one request and answers with its response, which the caller
// closes. A status outside 2xx is an error with the first of the agent's own
// message. act names the request in it. A nil body sends none.
func (a *corrosionAgent) post(ctx context.Context, client *http.Client, act, path string, body any) (*http.Response, error) {
	var payload io.Reader
	if body != nil {
		// The body is strings, numbers, and slices of them, so it always
		// marshals, and there is no failure here for a caller to answer.
		encoded, _ := json.Marshal(body)
		payload = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.base+path, payload)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		defer drain(resp.Body)
		message, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return nil, fmt.Errorf("%s: %s: %s", act, resp.Status, message)
	}
	return resp, nil
}

// eachLine calls read with each line of a stream of newline-delimited JSON
// events, until the stream ends or read fails.
func eachLine(body io.Reader, read func(line []byte) error) error {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), queryReadLimit)
	for scanner.Scan() {
		if len(scanner.Bytes()) == 0 {
			continue
		}
		if err := read(scanner.Bytes()); err != nil {
			// The scanner hands over the half line of a stream that broke, and
			// has the reason.
			return cmp.Or(scanner.Err(), err)
		}
	}
	return scanner.Err()
}

// The events a subscription stream carries that the reader acts on;
// every other event reads as a skipped one. A delete is a change event of
// the kind "delete", and it carries the last cells of a row that left the
// query's result. The row left for one of two causes: a statement deleted
// it from its table, or an update moved it out of the query's WHERE
// clause. The table row can still exist.
const (
	subscriptionColumns = "columns"
	subscriptionRow     = "row"
	subscriptionDelete  = "delete"
	subscriptionEnd     = "eoq"
	subscriptionError   = "error"
)

// One decoded event of a subscription stream.
type subscriptionEvent struct {
	kind    string
	columns []string
	cells   []any
	message string
}

// Reads one streamed subscription event. A row event is
// [rowid, [cells]] and a change event is [kind, rowid, [cells], id], so
// both carry their cells. An insert and an update read as a row, and a
// delete reads as a delete, because its cells are a row that is no longer
// in the query's result.
func decodeSubscriptionEvent(line []byte) (subscriptionEvent, error) {
	var event map[string]json.RawMessage
	if err := json.Unmarshal(line, &event); err != nil {
		return subscriptionEvent{}, err
	}
	if raw, held := event[subscriptionError]; held {
		var message string
		_ = json.Unmarshal(raw, &message)
		return subscriptionEvent{kind: subscriptionError, message: message}, nil
	}
	if raw, held := event[subscriptionColumns]; held {
		var columns []string
		if err := json.Unmarshal(raw, &columns); err != nil {
			return subscriptionEvent{}, err
		}
		return subscriptionEvent{kind: subscriptionColumns, columns: columns}, nil
	}
	if _, held := event[subscriptionEnd]; held {
		return subscriptionEvent{kind: subscriptionEnd}, nil
	}
	raw, held := event[subscriptionRow]
	at := 1
	if !held {
		raw, held = event["change"]
		at = 2
	}
	if !held {
		return subscriptionEvent{}, nil
	}
	var parts []json.RawMessage
	if err := json.Unmarshal(raw, &parts); err != nil {
		return subscriptionEvent{}, err
	}
	if len(parts) <= at {
		return subscriptionEvent{}, nil
	}
	var cells []any
	if err := json.Unmarshal(parts[at], &cells); err != nil {
		return subscriptionEvent{}, err
	}
	kind := subscriptionRow
	var change string
	if at == 2 && json.Unmarshal(parts[0], &change) == nil && change == subscriptionDelete {
		kind = subscriptionDelete
	}
	return subscriptionEvent{kind: kind, cells: cells}, nil
}

// decodeQueryEvent reads one streamed query event. A row event carries
// the row's cells, an error event carries a message, and the columns and
// end-of-query events carry neither, so they read as a skipped event.
func decodeQueryEvent(line []byte) (cells []any, isError bool, message string, err error) {
	var event map[string]json.RawMessage
	if err := json.Unmarshal(line, &event); err != nil {
		return nil, false, "", err
	}
	if raw, ok := event["error"]; ok {
		_ = json.Unmarshal(raw, &message)
		return nil, true, message, nil
	}
	raw, ok := event["row"]
	if !ok {
		return nil, false, "", nil
	}
	// A row event is [rowid, [cells...]], so the cells are the second
	// element of the pair.
	var pair []json.RawMessage
	if err := json.Unmarshal(raw, &pair); err != nil {
		return nil, false, "", err
	}
	if len(pair) != 2 {
		return nil, false, "", nil
	}
	if err := json.Unmarshal(pair[1], &cells); err != nil {
		return nil, false, "", err
	}
	return cells, false, "", nil
}

// decodeColumnsEvent reads the event that names a query's columns, and false
// for every other event.
func decodeColumnsEvent(line []byte) ([]string, bool) {
	var event struct {
		Columns []string `json:"columns"`
	}
	if err := json.Unmarshal(line, &event); err != nil || event.Columns == nil {
		return nil, false
	}
	return event.Columns, true
}
