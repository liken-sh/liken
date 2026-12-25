package main

// progressstore.go is the progress store's client: the HTTP shape a
// Corrosion agent answers, spoken to the progress agent in the same
// pod. Writes post statements to the transactions endpoint and reads
// post one statement to the queries endpoint. Nothing writes the
// database outside the agent, because a write outside it corrupts the
// CRDT clocks.
//
// The client is the catalog's in shape and not in code, because the two
// speak to different agents and their failures name different stores.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/liken-sh/liken/kubernetes/progressclock"
)

// The phase a running Play carries in the store. The phases past it are
// the Play's own, from the final status the operator publishes.
const playPhaseRunning = "Running"

// progressTables is every replicated table of the store.
var progressTables = []string{"plays", "play_people", "play_aliases",
	"recommendations", "recommendation_aliases", "recommendation_people"}

// progressStore writes to one Corrosion agent. base is the agent's API
// address, bound to loopback in the pod.
type progressStore struct {
	base string
	http *http.Client
}

// newProgressStore builds a client from the agent's base address and an
// HTTP client. A test hands in an httptest server's base and its
// client.
func newProgressStore(base string, httpClient *http.Client) *progressStore {
	return &progressStore{base: base, http: httpClient}
}

// defaultProgressClient is the HTTP client the role reaches its own
// agent with. It states no timeout, because every request bounds itself
// with a context.
func defaultProgressClient() *http.Client {
	return &http.Client{}
}

// playRow is one row of the plays table, as the store writes it and
// reads it back. The times are Unix seconds and the position and the
// duration are seconds, which is the shape the schema holds.
type playRow struct {
	Play     string
	Player   string
	Library  string
	Started  int64
	Ended    int64
	Item     int
	Position int
	Duration int
	Phase    string
	Season   int
	Episode  int
	Recorded int64
}

// recordPosition writes where one Play reached. The insert stamps the
// time the row started and the update moves everything a report
// carries, so a report for a Play the store has not seen creates its
// row.
//
// The answer is whether anything was written. The update names
// ended = 0 because a report the playback pod sends after the final
// must not reopen an ended row, and only an ended row leaves both
// statements with no row to change. So the rows the batch changed say
// whether this wrote.
func (s *progressStore) recordPosition(ctx context.Context, play string, item, position, duration int, at time.Time) (bool, error) {
	rows, err := s.applyRows(ctx, []statement{
		startPlay(play, at),
		{
			sql: `UPDATE plays SET item = ?, position = ?, duration = ?, phase = ?, recorded = ?` +
				` WHERE play = ? AND ended = 0 AND position_version='' AND attempt=0`,
			params: []any{item, position, duration, playPhaseRunning, at.Unix(), play},
		},
	})
	if err != nil {
		return false, err
	}
	return rows > 0, nil
}

// recordAudience writes what the operator knows about a Play: the
// Player it ran on, the Library the items came from, the episode, the
// people who watched, and the work's aliases.
//
// The write leaves the recorded time alone. The operator republishes
// the audience on every pass, and a bump here would make an idle Play
// read as recorded later than it was.
func (s *progressStore) recordAudience(ctx context.Context, play string, audience playAudience, at time.Time) error {
	statements := []statement{
		// Only an audience can assign a reused name. A delayed final
		// cannot take it back. Keep the previous viewing under its UID.
		startAttempt(play, at, audience.PlayUID, audience.Attempt, audience.Pod),
		{
			sql: `UPDATE plays SET player = ?1, library = ?2, season = ?3, episode = ?4` +
				` WHERE play = ?5 AND (player <> ?1 OR library <> ?2 OR season <> ?3 OR episode <> ?4)`,
			params: []any{audience.Player, audience.Library,
				audience.Season, audience.Episode, play},
		},
	}
	statements = append(archivePreviousPlay(play, audience.PlayUID), statements...)
	return s.apply(ctx, append(statements, replaceAudience(play, audience.People, audience.Aliases)...))
}

// replaceAudience writes the people and the aliases of one Play as two sets.
// It touches only the rows that differ, because the operator publishes the
// audience on every pass, and a row that is deleted and written again is a
// new version that every copy of the store receives.
func replaceAudience(play string, people []string, aliases map[string]string) []statement {
	providers := slices.Sorted(maps.Keys(aliases))
	statements := []statement{
		deleteOthers("play_people", "person", play, people),
		deleteOthers("play_aliases", "provider", play, providers),
	}
	for _, person := range people {
		statements = append(statements, statement{
			sql:    `INSERT INTO play_people (play, person) VALUES (?, ?) ON CONFLICT (play, person) DO NOTHING`,
			params: []any{play, person},
		})
	}
	for _, provider := range providers {
		statements = append(statements, statement{
			sql: `INSERT INTO play_aliases (play, provider, id) VALUES (?, ?, ?)` +
				` ON CONFLICT (play, provider) DO UPDATE SET id = excluded.id WHERE play_aliases.id <> excluded.id`,
			params: []any{play, provider, aliases[provider]},
		})
	}
	return statements
}

// deleteOthers deletes the rows of one Play whose key is not among those the
// Play keeps. table and column are constants this file names and never input.
func deleteOthers(table, column, play string, kept []string) statement {
	params := []any{play}
	for _, key := range kept {
		params = append(params, key)
	}
	return statement{
		sql: `DELETE FROM ` + table + ` WHERE play = ? AND ` + column +
			` NOT IN (` + strings.TrimSuffix(strings.Repeat("?, ", len(kept)), ", ") + `)`,
		params: params,
	}
}

// recordOutside writes one row whole from one message: a play that ran
// outside this cluster, or a mark a person set at the media browser. It
// writes the audience, the position, and the time of the event as the
// recorded time.
//
// A message with a newer time than the row wins, and an older one writes
// nothing, so a post that arrives late never moves a position backward.
// At the same second the message wins only when it says more than the row,
// by outsideSaysMore. A reconcile dates each play at Jellyfin's last played
// time, so it sends the same second again on every run, and this rule lets
// a corrected position replace the row.
//
// The read of the row comes first, because a Corrosion transaction cannot
// branch. The row names no Library, because no Play of this cluster wrote
// it.
func (s *progressStore) recordOutside(ctx context.Context, play string, outside outsidePlay) error {
	cells, err := s.row(ctx, `SELECT recorded, ended, position, position_version FROM plays WHERE play = ? LIMIT 1`, []any{play})
	if err != nil {
		return err
	}
	if len(cells) > 0 && len(cells) < 4 {
		return fmt.Errorf("the progress store: %d cells for the 4 columns of the row of %s", len(cells), play)
	}
	if outside.PositionVersion != "" && !progressclock.Acceptable(outside.PositionVersion, time.Now()) {
		return fmt.Errorf("invalid external position version")
	}
	if len(cells) == 4 && cells[3] != "" && outside.PositionVersion == "" && int64(cellInt(cells[0])) >= outside.At {
		return nil
	}
	if len(cells) == 4 && cells[3] != "" && outside.PositionVersion != "" {
		if held, _ := cells[3].(string); held >= outside.PositionVersion {
			return nil
		}
	} else if len(cells) > 0 {
		recorded := int64(cellInt(cells[0]))
		if recorded > outside.At {
			return nil
		}
		if recorded == outside.At && outside.PositionVersion == "" && !outsideSaysMore(outside, cellInt(cells[1]) != 0, cellInt(cells[2])) {
			return nil
		}
	}

	at := time.Unix(outside.At, 0).UTC()
	phase := playPhaseRunning
	var ended int64
	if outside.Ended {
		phase = playPhaseFinished
		ended = outside.At
	}
	statements := []statement{
		startPlay(play, at),
		{
			sql: `UPDATE plays SET player = ?, library = ?, season = ?, episode = ?,` +
				` position = ?, duration = ?, phase = ?, recorded = ?, ended = ?, position_version=? WHERE play = ?`,
			params: []any{outside.Player, "", outside.Season, outside.Episode,
				outside.Position, outside.Duration, phase, outside.At, ended, outside.PositionVersion, play},
		},
	}
	return s.apply(ctx, append(statements, replaceAudience(play, outside.People, outside.Aliases)...))
}

// outsideSaysMore answers whether a message at the row's own second says
// more than the row: an ended play over one still running, and with the
// same ended state a larger position. The same ended state and the same
// position say nothing more, so a message delivered again writes nothing.
//
// The order moves one way. A message that wins here leaves a row that the
// message it replaced cannot win against, so two publishers that disagree
// at one second never overwrite each other in turn.
func outsideSaysMore(outside outsidePlay, ended bool, position int) bool {
	if outside.Ended != ended {
		return outside.Ended
	}
	return outside.Position > position
}

// recordFinal writes the last status of a Play and marks the row ended.
// The operator reads that mark back off the bus before it releases the
// Play, so a Play is never deleted before its last position is here.
//
// Versioned observations keep their original time even when the
// final arrives late. A legacy final can set the position only once,
// before an assigned pod or versioned report has taken over.
func (s *progressStore) recordFinal(ctx context.Context, play string, final playFinal, position, duration int, at time.Time) error {
	if final.PositionVersion != "" || final.Attempt > 0 || (final.Position == "" && position == 0) {
		statements, err := versionedFinal(play, final, position, duration, at)
		if err != nil {
			return err
		}
		return s.apply(ctx, statements)
	}
	return s.apply(ctx, []statement{
		startPlay(play, at),
		{
			sql: `UPDATE plays SET phase = ?, item = ?, position = ?, duration = ?,` +
				` ended = ?, recorded = ? WHERE play = ? AND ended = 0 AND position_version='' AND attempt=0`,
			params: []any{final.Phase, final.Item, position, duration, at.Unix(), at.Unix(), play},
		},
		{sql: `UPDATE plays SET ended=?, phase=? WHERE play=? AND ended=0 AND position_version<>'' AND attempt=0`, params: []any{at.Unix(), final.Phase, play}},
	})
}

// startPlay creates one Play's row where there is none and stamps the
// time of that first write. A row that already stands is left alone, so
// every later write moves the columns it owns and no other.
func startPlay(play string, at time.Time) statement {
	return statement{
		sql:    `INSERT INTO plays (play, started, recorded) VALUES (?, ?, ?) ON CONFLICT (play) DO NOTHING`,
		params: []any{play, at.Unix(), at.Unix()},
	}
}

// forgetPerson takes one person out of every Play in this namespace's
// store. The Plays stay, because a Play with no people left is still a
// Player's row, and the people who remain in a shared Play stay with
// it. Every recommendation the person made or was given goes too. The row
// of each press stays, and it is why a press that the bus delivers again
// writes nobody back.
func (s *progressStore) forgetPerson(ctx context.Context, person string) error {
	return s.apply(ctx, []statement{
		{sql: `DELETE FROM play_people WHERE person = ?`, params: []any{person}},
		{sql: `DELETE FROM recommendation_people WHERE recommender = ? OR recipient = ?`, params: []any{person, person}},
	})
}

// cellInt reads one cell of a streamed row as an integer. A SqliteValue
// integer arrives as a JSON number, which decodes to float64.
func cellInt(cell any) int {
	number, _ := cell.(float64)
	return int(number)
}

// apply is applyRows for the callers that read no count.
func (s *progressStore) apply(ctx context.Context, statements []statement) error {
	_, err := s.applyRows(ctx, statements)
	return err
}

// applyRows posts one batch of statements. The batch is small by
// nature: one Play's audience is a row, its people, and its aliases, so
// there is no chunking here.
//
// The count is the rows every statement changed. A statement whose
// WHERE matches no row changes nothing and is no failure, so the count
// is how a guarded write learns that it wrote nothing.
func (s *progressStore) applyRows(ctx context.Context, statements []statement) (int, error) {
	body := make([]any, len(statements))
	for at, held := range statements {
		params := held.params
		if params == nil {
			params = []any{}
		}
		body[at] = []any{held.sql, params}
	}
	// The payload is strings, numbers, and slices of them, so it always
	// marshals, and there is no failure here for a caller to answer.
	payload, _ := json.Marshal(body)

	resp, err := s.post(ctx, transactionsPath, payload)
	if err != nil {
		return 0, err
	}
	defer drain(resp.Body)
	if err := progressFailure("write", resp); err != nil {
		return 0, err
	}

	var result transactionResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return 0, fmt.Errorf("the progress store: decoding the answer: %w", err)
	}
	// One result per statement is the contract, so a short answer is a
	// failure and never a batch that applied.
	if len(result.Results) != len(statements) {
		return 0, fmt.Errorf("the progress store: %d results for %d statements",
			len(result.Results), len(statements))
	}
	changed := 0
	for _, held := range result.Results {
		if held.Error != "" {
			return changed, fmt.Errorf("the progress store: %s", held.Error)
		}
		changed += held.RowsAffected
	}
	return changed, nil
}

// peersAlive reports whether the agent has a peer that is Alive. The
// agent's members table lists its peers and not the agent itself.
func (s *progressStore) peersAlive(ctx context.Context) (bool, error) {
	cells, err := s.row(ctx, aliveMembersSQL, nil)
	if err != nil {
		return false, err
	}
	return len(cells) > 0 && cellInt(cells[0]) > 0, nil
}

// row runs one read and answers the first row's cells, or nil where the
// query answered none. Every read this store makes names a LIMIT of
// one, so nothing here holds a result set.
func (s *progressStore) row(ctx context.Context, sql string, params []any) ([]any, error) {
	// A nil slice encodes as null, which the agent refuses.
	if params == nil {
		params = []any{}
	}
	payload, _ := json.Marshal([]any{sql, params})

	resp, err := s.post(ctx, queriesPath, payload)
	if err != nil {
		return nil, err
	}
	defer drain(resp.Body)
	if err := progressFailure("read", resp); err != nil {
		return nil, err
	}

	var first []any
	// The endpoint answers a query as newline-delimited JSON events, so
	// the reader holds one event at a time.
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), queryReadLimit)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		cells, isError, message, err := decodeQueryEvent(line)
		if err != nil {
			return nil, err
		}
		if isError {
			return nil, fmt.Errorf("the progress store: %s", message)
		}
		if cells != nil && first == nil {
			first = cells
		}
	}
	return first, scanner.Err()
}

// post sends one JSON payload to one of the agent's endpoints.
func (s *progressStore) post(ctx context.Context, path string, payload []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.base+path, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	return s.http.Do(req)
}

// progressFailure reads a non-2xx answer as the failure it is, with the
// first of the agent's own message.
func progressFailure(act string, resp *http.Response) error {
	if resp.StatusCode >= 200 && resp.StatusCode <= 299 {
		return nil
	}
	message, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	return fmt.Errorf("the progress store %s: %s: %s", act, resp.Status, message)
}
