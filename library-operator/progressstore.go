package main

// progressstore.go is the rows of the progress store: what the recorder
// writes about each Play, and the few reads it makes, in this pod's copy of
// the store.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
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

// progressStore reads and writes the rows of the progress store in one copy
// of it.
type progressStore struct {
	copy storeCopy
}

// newProgressStore builds the store that one Corrosion agent keeps, from the
// agent's base address and an HTTP client. A test gives the address and the
// client of its server.
func newProgressStore(base string, httpClient *http.Client) *progressStore {
	return &progressStore{copy: &corrosionAgent{store: "the progress store", base: base, http: httpClient}}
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
	return audienceStatements(play, people, aliases,
		`DO NOTHING`, `DO UPDATE SET id = excluded.id WHERE play_aliases.id <> excluded.id`)
}

// rewriteAudience is replaceAudience for a write that untilDurable repeats,
// so it also writes the rows that have their contents already.
func rewriteAudience(play string, people []string, aliases map[string]string) []statement {
	return audienceStatements(play, people, aliases,
		`DO UPDATE SET person = excluded.person`, `DO UPDATE SET id = excluded.id`)
}

// audienceStatements takes what to do with a person and with an alias that
// the store already has.
func audienceStatements(play string, people []string, aliases map[string]string, onPerson, onAlias string) []statement {
	providers := slices.Sorted(maps.Keys(aliases))
	statements := []statement{
		deleteOthers("play_people", "person", play, people),
		deleteOthers("play_aliases", "provider", play, providers),
	}
	for _, person := range people {
		statements = append(statements, statement{
			sql:    `INSERT INTO play_people (play, person) VALUES (?, ?) ON CONFLICT (play, person) ` + onPerson,
			params: []any{play, person},
		})
	}
	for _, provider := range providers {
		statements = append(statements, statement{
			sql:    `INSERT INTO play_aliases (play, provider, id) VALUES (?, ?, ?) ON CONFLICT (play, provider) ` + onAlias,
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
	_, err := s.writeOutside(ctx, play, outside)
	return err
}

// writeOutside is recordOutside with the name of the write, for a caller that
// waits until the row is safe on another machine. The name of a message that
// wrote nothing is everything that the copy held when the row was read.
func (s *progressStore) writeOutside(ctx context.Context, play string, outside outsidePlay) (writeMade, error) {
	order, at, err := s.compareOutside(ctx, play, outside)
	if err != nil {
		return writeMade{}, err
	}
	if order >= 0 {
		return at.unchanged(), nil
	}
	return s.copy.apply(ctx, append(outsideRow(play, outside),
		replaceAudience(play, outside.People, outside.Aliases)...))
}

// rewriteOutside writes the row of one message again after an errWriteAgain.
// written says that this message wrote the row a moment ago, and not in an
// earlier delivery. Only then does it write its people and its aliases once
// more, because a person can have been forgotten since an earlier delivery.
// In every other case where the row stands, the row stays as it is, with the
// people it has.
func (s *progressStore) rewriteOutside(ctx context.Context, play string, outside outsidePlay, written bool, named []storeRow) (writeMade, error) {
	order, _, err := s.compareOutside(ctx, play, outside)
	if err != nil {
		return writeMade{}, err
	}
	statements, err := s.deletedAgain(ctx, named)
	if err != nil {
		return writeMade{}, err
	}
	if order < 0 || order == 0 && written {
		statements = append(append(statements, outsideRow(play, outside)...),
			rewriteAudience(play, outside.People, outside.Aliases)...)
	} else {
		statements = append(statements, rewritePlay(play),
			statement{sql: `UPDATE play_people SET person = person WHERE play = ?`, params: []any{play}},
			statement{sql: `UPDATE play_aliases SET id = id WHERE play = ?`, params: []any{play}})
	}
	return s.copy.apply(ctx, statements)
}

// compareOutside answers -1 where the message wins over the row or there is
// no row, 0 where the row says what the message says, and 1 where the row
// wins. The cursor is that of the read.
func (s *progressStore) compareOutside(ctx context.Context, play string, outside outsidePlay) (int, cursor, error) {
	cells, at, err := s.rowAt(ctx, `SELECT recorded, ended, position, position_version FROM plays WHERE play = ? LIMIT 1`, []any{play})
	if err != nil {
		return 0, at, err
	}
	if len(cells) > 0 && len(cells) < 4 {
		return 0, at, fmt.Errorf("the progress store: %d cells for the 4 columns of the row of %s", len(cells), play)
	}
	if outside.PositionVersion != "" && !progressclock.Acceptable(outside.PositionVersion, time.Now()) {
		return 0, at, fmt.Errorf("invalid external position version")
	}
	if len(cells) == 0 {
		return -1, at, nil
	}
	version, _ := cells[3].(string)
	if version != "" && outside.PositionVersion != "" {
		return strings.Compare(version, outside.PositionVersion), at, nil
	}
	recorded, ended, position := cellNumber(cells[0]), cellNumber(cells[1]) != 0, int(cellNumber(cells[2]))
	switch {
	case recorded != outside.At:
		return cmp.Compare(recorded, outside.At), at, nil
	case version != "":
		return 1, at, nil
	case outside.PositionVersion != "" || outsideSaysMore(outside, ended, position):
		return -1, at, nil
	case ended == outside.Ended && position == outside.Position:
		return 0, at, nil
	default:
		return 1, at, nil
	}
}

// outsideRow writes the row of plays whole from one message.
func outsideRow(play string, outside outsidePlay) []statement {
	at := time.Unix(outside.At, 0).UTC()
	phase := playPhaseRunning
	var ended int64
	if outside.Ended {
		phase = playPhaseFinished
		ended = outside.At
	}
	return []statement{
		startPlay(play, at),
		{
			sql: `UPDATE plays SET player = ?, library = ?, season = ?, episode = ?,` +
				` position = ?, duration = ?, phase = ?, recorded = ?, ended = ?, position_version=? WHERE play = ?`,
			params: []any{outside.Player, "", outside.Season, outside.Episode,
				outside.Position, outside.Duration, phase, outside.At, ended, outside.PositionVersion, play},
		},
	}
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

// recordFinal writes the last status of a Play and marks the row ended. It
// also answers its statements, which can run again (acknowledge).
//
// Versioned observations keep their original time even when the
// final arrives late. A legacy final can set the position only once,
// before an assigned pod or versioned report has taken over.
func (s *progressStore) recordFinal(ctx context.Context, play string, final playFinal, position, duration int, at time.Time) (writeMade, []statement, error) {
	statements := []statement{
		startPlay(play, at),
		{
			sql: `UPDATE plays SET phase = ?, item = ?, position = ?, duration = ?,` +
				` ended = ?, recorded = ? WHERE play = ? AND ended = 0 AND position_version='' AND attempt=0`,
			params: []any{final.Phase, final.Item, position, duration, at.Unix(), at.Unix(), play},
		},
		{sql: `UPDATE plays SET ended=?, phase=? WHERE play=? AND ended=0 AND position_version<>'' AND attempt=0`, params: []any{at.Unix(), final.Phase, play}},
	}
	if final.PositionVersion != "" || final.Attempt > 0 || (final.Position == "" && position == 0) {
		var err error
		if statements, err = versionedFinal(play, final, position, duration, at); err != nil {
			return writeMade{}, nil, err
		}
	}
	made, err := s.copy.apply(ctx, statements)
	return made, statements, err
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

// isOfPlay says whether the row is that of a Play, or one of its people or
// aliases.
func (r storeRow) isOfPlay(play string) bool {
	return (r.table == "plays" || r.table == "play_people" || r.table == "play_aliases") && r.key[0] == play
}

// rewritePlay writes the row of a Play again as it stands (rewrite).
func rewritePlay(play string) statement {
	return statement{sql: `UPDATE plays SET recorded = recorded WHERE play = ?`, params: []any{play}}
}

// forgetPerson takes one person out of every Play in this namespace's
// store. The Plays stay, because a Play with no people left is still a
// Player's row, and the people who remain in a shared Play stay with
// it. Every recommendation the person made or was given goes too. The row
// of each press stays, and it is why a press that the bus delivers again
// writes nobody back.
//
// It returns once other machines have the deletions, so none of them can
// bring the person back.
func (s *progressStore) forgetPerson(ctx context.Context, person string) error {
	deletes := []statement{
		{sql: `DELETE FROM play_people WHERE person = ?`, params: []any{person}},
		{sql: `DELETE FROM recommendation_people WHERE recommender = ? OR recipient = ?`, params: []any{person, person}},
	}
	made, err := s.copy.apply(ctx, deletes)
	if err != nil {
		return err
	}
	return s.untilDurable(ctx, made, rewrite{
		again: s.repeat(deletes),
		own: func(row storeRow) bool {
			return (row.table == "play_people" || row.table == "recommendation_people") &&
				slices.Contains(row.key[1:], person)
		},
	})
}

// untilDurable is the wait of the role before it clears or answers a message,
// because the message is the only other copy of the rows until then.
// Corrosion cannot tell, and the role then goes on without an answer.
func (s *progressStore) untilDurable(ctx context.Context, made writeMade, w rewrite) error {
	err := untilDurable(ctx, s.copy, made, w)
	if errors.Is(err, errCannotTell) {
		return nil
	}
	return err
}

// repeat is a rewrite.again for statements that can run any number of times.
func (s *progressStore) repeat(statements []statement) func(context.Context, []storeRow) (writeMade, error) {
	return func(ctx context.Context, named []storeRow) (writeMade, error) {
		deleted, err := s.deletedAgain(ctx, named)
		if err != nil {
			return writeMade{}, err
		}
		return s.copy.apply(ctx, append(deleted, statements...))
	}
}

// progressKeys is the primary key of each table of the store.
var progressKeys = map[string][]string{
	"plays":                  {"play"},
	"play_people":            {"play", "person"},
	"play_aliases":           {"play", "provider"},
	"recommendations":        {"recommendation"},
	"recommendation_aliases": {"recommendation", "provider"},
	"recommendation_people":  {"recommendation", "recommender", "recipient"},
}

// deletedAgain deletes once more each named row that this copy does not
// have. A delete changes nothing where there is no row, so the row is
// inserted first, in the same transaction.
func (s *progressStore) deletedAgain(ctx context.Context, named []storeRow) ([]statement, error) {
	var statements []statement
	for _, row := range named {
		columns := progressKeys[row.table]
		if len(columns) == 0 || len(columns) != len(row.key) {
			return nil, fmt.Errorf("the progress store named a row of %s with a key of %d values", row.table, len(row.key))
		}
		key := make([]any, len(row.key))
		for i, value := range row.key {
			key[i] = value
		}
		where := ` FROM ` + row.table + ` WHERE ` + strings.Join(columns, ` = ? AND `) + ` = ?`
		cells, err := s.row(ctx, `SELECT 1`+where+` LIMIT 1`, key)
		if err != nil {
			return nil, err
		}
		if cells != nil {
			continue
		}
		statements = append(statements,
			statement{
				sql: `INSERT INTO ` + row.table + ` (` + strings.Join(columns, `, `) + `) VALUES (` +
					strings.TrimSuffix(strings.Repeat(`?, `, len(columns)), `, `) + `)`,
				params: key,
			},
			statement{sql: `DELETE` + where, params: key})
	}
	return statements, nil
}

// apply is applyRows for the callers that read no count.
func (s *progressStore) apply(ctx context.Context, statements []statement) error {
	_, err := s.applyRows(ctx, statements)
	return err
}

// applyRows runs one batch of statements in one transaction. The batch is
// small by nature: one Play's audience is a row, its people, and its aliases,
// so there is no chunking here.
//
// The count is the rows every statement changed. A statement whose
// WHERE matches no row changes nothing and is no failure, so the count
// is how a guarded write learns that it wrote nothing.
func (s *progressStore) applyRows(ctx context.Context, statements []statement) (int, error) {
	made, err := s.copy.apply(ctx, statements)
	return made.applied, err
}

// peersAlive reports whether the agent has a peer that is Alive. The
// agent's members table lists its peers and not the agent itself.
func (s *progressStore) peersAlive(ctx context.Context) (bool, error) {
	cells, err := s.row(ctx, aliveMembersSQL, nil)
	if err != nil {
		return false, err
	}
	return len(cells) > 0 && cellNumber(cells[0]) > 0, nil
}

// row runs one read and answers the first row's cells, or nil where the
// query answered none. Every read this store makes names a LIMIT of
// one, so nothing here holds a result set.
func (s *progressStore) row(ctx context.Context, sql string, params []any) ([]any, error) {
	first, _, err := s.rowAt(ctx, sql, params)
	return first, err
}

// rowAt is row with the cursor of the read.
func (s *progressStore) rowAt(ctx context.Context, sql string, params []any) ([]any, cursor, error) {
	var first []any
	at, err := s.copy.query(ctx, statement{sql: sql, params: params}, nil, func(cells []any) error {
		if first == nil {
			first = cells
		}
		return nil
	})
	return first, at, err
}
