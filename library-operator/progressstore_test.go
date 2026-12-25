package main

// What these tests prove: the rows the progress store writes and reads,
// against a real SQLite database loaded with the shipped progress
// schema, so a statement that names a column the schema does not have
// fails here.

import (
	"database/sql"
	"testing"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// The time every test here records at, so a written row carries a value
// a test can name.
var testRecordedAt = time.Unix(1_700_000_000, 0).UTC()

// newSQLiteProgressStore serves the progress schema over the two
// endpoints a Corrosion agent answers, and hands back the store the
// progress role writes through.
func newSQLiteProgressStore(t *testing.T) (*progressStore, *sql.DB) {
	t.Helper()
	db := newSQLiteProgress(t)
	server := apiservertest.Start(t, &sqliteAgent{db: db})
	return newProgressStore(apiservertest.Host, server.Client()), db
}

// The first position report creates the row, stamps the time it
// started, and marks the Play running.
func TestTheFirstPositionCreatesTheRow(t *testing.T) {
	store, db := newSQLiteProgressStore(t)

	wrote, err := store.recordPosition(t.Context(), "play-1", 2, 61, 3600, testRecordedAt)
	if err != nil {
		t.Fatal(err)
	}

	if !wrote {
		t.Error("the store says it wrote no position for a Play that is running")
	}

	row := heldPlay(t, db, "play-1")
	if row.Item != 2 || row.Position != 61 || row.Duration != 3600 {
		t.Errorf("row = %+v, want the reported item, position, and duration", row)
	}
	if row.Phase != playPhaseRunning {
		t.Errorf("phase = %q, want %q", row.Phase, playPhaseRunning)
	}
	if row.Started != testRecordedAt.Unix() || row.Recorded != testRecordedAt.Unix() {
		t.Errorf("row = %+v, want the time of the first write", row)
	}
	if row.Ended != 0 {
		t.Errorf("ended = %d, want 0 while the Play runs", row.Ended)
	}
}

// A later report moves the position and the recorded time and leaves
// the time the Play started where it was.
func TestALaterPositionKeepsTheStart(t *testing.T) {
	store, db := newSQLiteProgressStore(t)
	if _, err := store.recordPosition(t.Context(), "play-1", 0, 10, 3600, testRecordedAt); err != nil {
		t.Fatal(err)
	}

	later := testRecordedAt.Add(time.Minute)
	if _, err := store.recordPosition(t.Context(), "play-1", 0, 70, 3600, later); err != nil {
		t.Fatal(err)
	}

	row := heldPlay(t, db, "play-1")
	if row.Started != testRecordedAt.Unix() {
		t.Errorf("started = %d, want the first write %d", row.Started, testRecordedAt.Unix())
	}
	if row.Position != 70 || row.Recorded != later.Unix() {
		t.Errorf("row = %+v, want the later position and time", row)
	}
}

// The audience names the Player, the Library, and the episode, and it
// writes one row per person and one per alias.
func TestTheAudienceWritesItsPeopleAndAliases(t *testing.T) {
	store, db := newSQLiteProgressStore(t)
	audience := playAudience{
		Player: "living-room", Library: "series",
		People:  []string{"person-a", "person-b"},
		Aliases: map[string]string{"tmdb": "2101", "imdb": "tt9002101"},
		Season:  3, Episode: 5,
	}

	if err := store.recordAudience(t.Context(), "play-1", audience, testRecordedAt); err != nil {
		t.Fatal(err)
	}

	row := heldPlay(t, db, "play-1")
	if row.Player != "living-room" || row.Library != "series" {
		t.Errorf("row = %+v, want the Player and the Library", row)
	}
	if row.Season != 3 || row.Episode != 5 {
		t.Errorf("row = %+v, want the season and the episode", row)
	}
	if row.Phase != "" {
		t.Errorf("phase = %q, want no phase from an audience alone", row.Phase)
	}
	if people := heldPeople(t, db, "play-1"); len(people) != 2 || people["person-a"] != 1 || people["person-b"] != 1 {
		t.Errorf("people = %v, want person-a and person-b", people)
	}
	if aliases := heldAliases(t, db, "play-1"); aliases["tmdb"] != "2101" || aliases["imdb"] != "tt9002101" {
		t.Errorf("aliases = %v, want the two provider ids", aliases)
	}
}

// A second audience replaces the sets, so a person who left the room
// and an alias the operator no longer states are gone.
func TestASecondAudienceReplacesTheSets(t *testing.T) {
	store, db := newSQLiteProgressStore(t)
	first := playAudience{People: []string{"person-a", "person-b"}, Aliases: map[string]string{"tmdb": "2101", "imdb": "tt9002101"}}
	if err := store.recordAudience(t.Context(), "play-1", first, testRecordedAt); err != nil {
		t.Fatal(err)
	}

	second := playAudience{People: []string{"person-a"}, Aliases: map[string]string{"tmdb": "2101"}}
	if err := store.recordAudience(t.Context(), "play-1", second, testRecordedAt); err != nil {
		t.Fatal(err)
	}

	people := heldPeople(t, db, "play-1")
	if len(people) != 1 || people["person-a"] != 1 {
		t.Errorf("people = %v, want person-a alone", people)
	}
	aliases := heldAliases(t, db, "play-1")
	if len(aliases) != 1 || aliases["tmdb"] != "2101" {
		t.Errorf("aliases = %v, want the tmdb id alone", aliases)
	}
}

// An audience for a Play with no row creates one, so an audience that
// arrives before the first position still holds the people.
func TestAnAudienceCreatesTheRowItNames(t *testing.T) {
	store, db := newSQLiteProgressStore(t)

	if err := store.recordAudience(t.Context(), "play-1",
		playAudience{Player: "bedroom"}, testRecordedAt); err != nil {
		t.Fatal(err)
	}

	row := heldPlay(t, db, "play-1")
	if row.Play != "play-1" || row.Player != "bedroom" || row.Started != testRecordedAt.Unix() {
		t.Errorf("row = %+v, want the row an audience created", row)
	}
}

// The final marks the row ended, so the operator releases the Play's
// finalizer knowing the last position is in the store.
func TestTheFinalMarksTheRowEnded(t *testing.T) {
	store, db := newSQLiteProgressStore(t)
	if _, err := store.recordPosition(t.Context(), "play-1", 0, 10, 3600, testRecordedAt); err != nil {
		t.Fatal(err)
	}

	ended := testRecordedAt.Add(time.Hour)
	if _, _, err := store.recordFinal(t.Context(), "play-1",
		playFinal{Phase: "Finished", Item: 1}, 3599, 3600, ended); err != nil {
		t.Fatal(err)
	}

	row := heldPlay(t, db, "play-1")
	if row.Phase != "Finished" || row.Item != 1 || row.Position != 3599 || row.Duration != 3600 {
		t.Errorf("row = %+v, want the final status", row)
	}
	if row.Ended != ended.Unix() || row.Recorded != ended.Unix() {
		t.Errorf("row = %+v, want the time the Play ended", row)
	}
}

// A final that arrives for a row that is already ended changes no column.
// The operator publishes a Play's final again when the Play outlives the
// release of its progress finalizer, and the row keeps the time the Play
// ended, so a mark a person pressed between the two stays the newest row.
func TestASecondFinalLeavesTheEndedRowAlone(t *testing.T) {
	store, db := newSQLiteProgressStore(t)
	final := playFinal{Phase: playPhaseFinished, Item: 1}
	if _, _, err := store.recordFinal(t.Context(), "play-1", final, 472, 7200, testRecordedAt); err != nil {
		t.Fatal(err)
	}

	later := testRecordedAt.Add(5 * time.Minute)
	if _, _, err := store.recordFinal(t.Context(), "play-1", final, 472, 7200, later); err != nil {
		t.Fatal(err)
	}

	row := heldPlay(t, db, "play-1")
	if row.Ended != testRecordedAt.Unix() || row.Recorded != testRecordedAt.Unix() {
		t.Errorf("row = %+v, want the time of the first final", row)
	}
}

// A position that arrives after the final changes no column and says
// it wrote nothing.
func TestAPositionAfterTheFinalWritesNothing(t *testing.T) {
	store, db := newSQLiteProgressStore(t)
	final := playFinal{Phase: playPhaseFinished, Item: 1}
	if _, _, err := store.recordFinal(t.Context(), "play-1", final, 472, 7200, testRecordedAt); err != nil {
		t.Fatal(err)
	}

	later := testRecordedAt.Add(time.Second)
	wrote, err := store.recordPosition(t.Context(), "play-1", 1, 473, 7200, later)
	if err != nil {
		t.Fatal(err)
	}

	if wrote {
		t.Error("the store says it wrote a position over an ended row")
	}
	row := heldPlay(t, db, "play-1")
	if row.Position != 472 || row.Phase != playPhaseFinished {
		t.Errorf("row = %+v, want the final's position and phase", row)
	}
	if row.Ended != testRecordedAt.Unix() || row.Recorded != testRecordedAt.Unix() {
		t.Errorf("row = %+v, want the time of the final", row)
	}
}

// The time the outside plays here are recorded at, which is the time the
// event carries and not the time of the write.
const testOutsideAt int64 = 1_757_300_000

// One outside play writes the whole row: the player, the episode, the people,
// the aliases, the position, and the time of the event as the recorded time.
func TestAnOutsidePlayWritesTheWholeRow(t *testing.T) {
	store, db := newSQLiteProgressStore(t)
	outside := outsidePlay{
		Player:  "jellyfin",
		People:  []string{"person-a"},
		Aliases: map[string]string{"tmdb": "1101", "imdb": "tt9001101"},
		Season:  2, Episode: 4,
		Position: 4210, Duration: 8160, At: testOutsideAt,
	}

	if err := store.recordOutside(t.Context(), "jellyfin-7-19", outside); err != nil {
		t.Fatal(err)
	}

	row := heldPlay(t, db, "jellyfin-7-19")
	if row.Player != "jellyfin" || row.Library != "" {
		t.Errorf("row = %+v, want the outside player and no Library", row)
	}
	if row.Season != 2 || row.Episode != 4 || row.Position != 4210 || row.Duration != 8160 {
		t.Errorf("row = %+v, want the episode, the position, and the duration", row)
	}
	if row.Phase != playPhaseRunning || row.Ended != 0 {
		t.Errorf("row = %+v, want a play still running", row)
	}
	if row.Recorded != testOutsideAt || row.Started != testOutsideAt {
		t.Errorf("row = %+v, want the time of the event", row)
	}
	if people := heldPeople(t, db, "jellyfin-7-19"); len(people) != 1 || people["person-a"] != 1 {
		t.Errorf("people = %v, want person-a", people)
	}
	if aliases := heldAliases(t, db, "jellyfin-7-19"); aliases["tmdb"] != "1101" || aliases["imdb"] != "tt9001101" {
		t.Errorf("aliases = %v, want the two provider ids", aliases)
	}
}

// The newer event wins. A message whose time is before the time the row
// holds writes nothing, so a post that arrives late never moves a position
// backward. A message at the same second with a smaller position writes
// nothing too, and progressoutsidetie_test.go holds the rest of the rule
// for the same second.
func TestTheNewerOutsidePlayWins(t *testing.T) {
	cases := []struct {
		name     string
		at       int64
		position int
		want     int
		recorded int64
	}{
		{name: "an older event", at: testOutsideAt - 60, position: 10, want: 4210, recorded: testOutsideAt},
		{name: "the same second", at: testOutsideAt, position: 10, want: 4210, recorded: testOutsideAt},
		{name: "a newer event", at: testOutsideAt + 60, position: 7000, want: 7000, recorded: testOutsideAt + 60},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			store, db := newSQLiteProgressStore(t)
			first := outsidePlay{Player: "jellyfin", People: []string{"person-a"},
				Position: 4210, Duration: 8160, At: testOutsideAt}
			if err := store.recordOutside(t.Context(), "jellyfin-7-19", first); err != nil {
				t.Fatal(err)
			}

			second := outsidePlay{Player: "jellyfin", People: []string{"person-b"},
				Position: testCase.position, Duration: 8160, At: testCase.at}
			if err := store.recordOutside(t.Context(), "jellyfin-7-19", second); err != nil {
				t.Fatal(err)
			}

			row := heldPlay(t, db, "jellyfin-7-19")
			if row.Position != testCase.want || row.Recorded != testCase.recorded {
				t.Errorf("row = %+v, want position %d recorded %d",
					row, testCase.want, testCase.recorded)
			}
		})
	}
}

// A message the store did not take leaves the people it did not write, which
// is how a reader sees that the whole apply was skipped.
func TestAnOlderOutsidePlayLeavesThePeople(t *testing.T) {
	store, db := newSQLiteProgressStore(t)
	first := outsidePlay{Player: "jellyfin", People: []string{"person-a"}, At: testOutsideAt}
	if err := store.recordOutside(t.Context(), "jellyfin-7-19", first); err != nil {
		t.Fatal(err)
	}

	older := outsidePlay{Player: "jellyfin", People: []string{"person-b"}, At: testOutsideAt - 60}
	if err := store.recordOutside(t.Context(), "jellyfin-7-19", older); err != nil {
		t.Fatal(err)
	}

	people := heldPeople(t, db, "jellyfin-7-19")
	if len(people) != 1 || people["person-a"] != 1 {
		t.Errorf("people = %v, want person-a alone", people)
	}
}

// A stop marks the row ended and finished, which is what a screen reads as a
// work watched to the end.
func TestAnEndedOutsidePlayMarksTheRowEnded(t *testing.T) {
	store, db := newSQLiteProgressStore(t)
	running := outsidePlay{Player: "jellyfin", Position: 4210, Duration: 8160, At: testOutsideAt}
	if err := store.recordOutside(t.Context(), "jellyfin-7-19", running); err != nil {
		t.Fatal(err)
	}

	stopped := outsidePlay{Player: "jellyfin", Position: 8160, Duration: 8160,
		Ended: true, At: testOutsideAt + 3600}
	if err := store.recordOutside(t.Context(), "jellyfin-7-19", stopped); err != nil {
		t.Fatal(err)
	}

	row := heldPlay(t, db, "jellyfin-7-19")
	if row.Phase != playPhaseFinished || row.Position != 8160 {
		t.Errorf("row = %+v, want the finished phase and the last position", row)
	}
	if row.Ended != testOutsideAt+3600 || row.Recorded != testOutsideAt+3600 {
		t.Errorf("row = %+v, want the time the play stopped", row)
	}
}

// Forgetting a person takes their rows out of every Play and leaves the
// Plays and the people who remain, because a shared record belongs to
// the people who are still in it.
func TestForgettingAPersonLeavesThePlaysAndTheOthers(t *testing.T) {
	store, db := newSQLiteProgressStore(t)
	if err := store.recordAudience(t.Context(), "play-1",
		playAudience{People: []string{"person-a", "person-b"}}, testRecordedAt); err != nil {
		t.Fatal(err)
	}

	if err := store.forgetPerson(t.Context(), "person-b"); err != nil {
		t.Fatal(err)
	}

	people := heldPeople(t, db, "play-1")
	if len(people) != 1 || people["person-a"] != 1 {
		t.Errorf("people = %v, want person-a alone", people)
	}
	if heldPlay(t, db, "play-1").Play != "play-1" {
		t.Error("forgetting a person took the Play's own row")
	}
}

// A store whose agent refuses the write answers the failure, so the
// role logs it and drops the message.
func TestTheStoreAnswersTheFailureItsAgentGives(t *testing.T) {
	db := newSQLiteProgress(t)
	agent := &sqliteAgent{db: db, transactionsLeft: 1}
	server := apiservertest.Start(t, agent)
	store := newProgressStore(apiservertest.Host, server.Client())

	_, err := store.recordPosition(t.Context(), "play-1", 0, 10, 3600, testRecordedAt)

	if err == nil {
		t.Fatal("the store hid a refused write")
	}
}

// heldPlay reads one plays row straight out of the database, so a test
// reads what the agent holds and not what the store answered.
func heldPlay(t *testing.T, db *sql.DB, play string) playRow {
	t.Helper()
	row := playRow{}
	err := db.QueryRow(`SELECT play, player, library, started, ended, item, position,`+
		` duration, phase, season, episode, recorded FROM plays WHERE play = ?`, play).Scan(
		&row.Play, &row.Player, &row.Library, &row.Started, &row.Ended,
		&row.Item, &row.Position, &row.Duration, &row.Phase, &row.Season, &row.Episode, &row.Recorded)
	if err == sql.ErrNoRows {
		return playRow{}
	}
	if err != nil {
		t.Fatal(err)
	}
	return row
}

func heldPeople(t *testing.T, db *sql.DB, play string) map[string]int {
	t.Helper()
	rows, err := db.Query(`SELECT person FROM play_people WHERE play = ?`, play)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	held := map[string]int{}
	for rows.Next() {
		var person string
		if err := rows.Scan(&person); err != nil {
			t.Fatal(err)
		}
		held[person]++
	}
	return held
}

func heldAliases(t *testing.T, db *sql.DB, play string) map[string]string {
	t.Helper()
	rows, err := db.Query(`SELECT provider, id FROM play_aliases WHERE play = ?`, play)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	held := map[string]string{}
	for rows.Next() {
		var provider, id string
		if err := rows.Scan(&provider, &id); err != nil {
			t.Fatal(err)
		}
		held[provider] = id
	}
	return held
}
