package main

// What these tests prove: the answers in programs/testdata/close are those of
// this program. Each one is a whole run of the close container over an
// invented library: the rows that were there, the notes of the scan, and the
// environment, and then the rows, the webhooks, the messages, and the log that
// came of them. RECORD=1 writes them. RECORD_MORE names a directory for the
// runs of 200 other libraries, which the tests in programs/ read from
// RECORDED_FROM.

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/sqlite-operator/notify/notifytest"
)

// One run of the close container, and what came of it.
type recordedClose struct {
	Environment map[string]string `json:"environment"`
	// The rows before, as SQL.
	Rows []string `json:"rows"`
	// The notes of the scan on the phases volume.
	Notes map[string]string `json:"notes"`
	// The answers of each receiver in turn, by its host: a status, and the
	// address of a redirect. The last one repeats.
	Receivers map[string][]string `json:"receivers"`

	// Every row after, by its table.
	After map[string][]string `json:"after"`
	// The head of each request to each receiver, and the body that all of
	// them have but those of a redirect that drops it.
	Requests map[string][]string `json:"requests"`
	Body     string              `json:"body"`
	// The retained messages, by their topics.
	Messages map[string]string `json:"messages"`
	Log      []string          `json:"log"`
}

// The tables that a close writes, and those it reads and must leave alone.
var recordedTables = []string{"runs", "tallies", "sets", "marks", "movies", "files", "file_items", "streams", "genres"}

func TestTheRecordedClosesAreCurrent(t *testing.T) {
	for name, run := range closesToRecord() {
		t.Run(name, func(t *testing.T) {
			keepRecorded(t, "close/"+name+".json", closeRecorded(t, run))
		})
	}
}

func TestMoreClosesCanBeRecorded(t *testing.T) {
	dir := os.Getenv("RECORD_MORE")
	if dir == "" {
		t.Skip("RECORD_MORE is unset")
	}
	for seed := range 200 {
		kind := []string{libraryKindMovies, libraryKindSeries}[seed%2]
		encoded, err := json.Marshal(closeRecorded(t, randomClose(uint64(1000+seed), kind, 4+seed%30)))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("more-%03d.json", seed)), encoded, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// The runs that the repository keeps.
func closesToRecord() map[string]recordedClose {
	nothing := func() recordedClose {
		return recordedClose{Environment: closeEnvironment(libraryKindMovies), Notes: map[string]string{}}
	}
	empty := nothing()

	unnoted := nothing()
	unnoted.Environment[libraryWebhooksVariable] = `["http://one.test/hook"]`

	unchanged := nothing()
	unchanged.Environment[libraryWebhooksVariable] = `["http://one.test/hook"]`
	unchanged.Notes[videosBeforeNote] = `{"gone.mkv":{"size":1,"modified":2}}`

	answers := randomClose(7, libraryKindMovies, 1)
	answers.Environment[libraryWebhooksVariable] = `["http://one.test/hook?key=a%20b","https://two.test:8443/","http://three.test/a b",` +
		`"http://four.test/moved","http://five.test/found","no address","http://six.test/refused","mailto:somebody@example.org",` +
		`"http://seven.test/loop","http://user:word@eight.test/hook"]`
	answers.Environment[webhookTokenVariable(1)] = "s3cret"
	answers.Environment[webhookTokenVariable(3)] = "other"
	answers.Environment[webhookTokenVariable(4)] = "third"
	answers.Environment[webhookTokenVariable(9)] = "fourth"
	answers.Notes = map[string]string{videosBeforeNote: "{}", walkScopeNote: walkFolders}
	answers.Receivers = map[string][]string{
		"one.test": {"503", "429", "408", "500", "204"}, "two.test:8443": {"201"}, "three.test": {"401"},
		"four.test": {"307 http://else.test/hook", "308 /again", "200"}, "else.test": {"308 http://four.test/back"},
		"five.test": {"302 http://else2.test/seen"}, "else2.test": {"200"},
		"seven.test": {"307 /loop"}, "eight.test": {"204"},
	}

	never := randomClose(7, libraryKindMovies, 1)
	never.Environment[libraryWebhooksVariable] = `["http://one.test/hook"]`
	never.Notes = map[string]string{videosBeforeNote: "{}"}
	never.Receivers = map[string][]string{"one.test": {"503"}}

	return map[string]recordedClose{
		"empty": empty, "unnoted": unnoted, "unchanged": unchanged, "answers": answers, "never": never,
		"films": randomClose(1, libraryKindMovies, 9), "shows": randomClose(2, libraryKindSeries, 6),
	}
}

func closeEnvironment(kind string) map[string]string {
	return map[string]string{
		libraryNamespaceVariable: "house", libraryNameVariable: "films", libraryKindVariable: kind, libraryWorkerVariable: workerEnrich,
		jobNameVariable: "films-walk-1", libraryContainerVariable: closeMode, topicBaseVariable: "liken/library",
		busAddressVariable: "mqtt://broker.test:1883",
	}
}

// Runs the close container over one library and keeps what came of it.
func closeRecorded(t *testing.T, recorded recordedClose) recordedClose {
	t.Helper()
	dir := testDatabase(t, catalogSchemaPath)
	db, err := sql.Open("sqlite", filepath.Join(dir, "database.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("BEGIN;\n" + strings.Join(recorded.Rows, ";\n") + ";\nCOMMIT"); err != nil {
		t.Fatal(err)
	}
	phases := t.TempDir()
	for name, note := range recorded.Notes {
		if err := os.WriteFile(filepath.Join(phases, name), []byte(note), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, value := range recorded.Environment {
		t.Setenv(name, value)
	}
	t.Setenv(libraryPhasesVariable, phases)
	t.Setenv(catalogDatabaseVariable, dir)
	defer func() {
		for name := range recorded.Environment {
			os.Unsetenv(name)
		}
	}()

	synctest.Test(t, func(t *testing.T) {
		var agent *notifytest.Server
		log := &syncLog{}
		run, err := newCloseRun(log)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(run.catalog.copy.(*storeFile).close)
		run.catalog, agent = databaseCatalog(t, dir)
		agent.Changed()
		run.board.changes = tickingBoard(t).changes
		broker := newRetainBroker(t)
		run.dial = broker.dial
		receivers := &recordedReceivers{answers: recorded.Receivers, requests: map[string][]string{}}
		run.webhooks.client.Transport = &http.Transport{DialContext: receivers.dial, DialTLSContext: receivers.dial, DisableKeepAlives: true}

		if err := run.runJob(t.Context()); err != nil {
			t.Fatal(err)
		}

		recorded.Requests = receivers.requests
		for _, requests := range recorded.Requests {
			for at, request := range requests {
				head, body, _ := strings.Cut(request, "\r\n\r\n")
				requests[at] = head
				if body != "" && recorded.Body != "" && body != recorded.Body {
					t.Error("two requests of one run have different bodies")
				}
				recorded.Body = cmp.Or(body, recorded.Body)
			}
		}
		recorded.Messages = map[string]string{}
		for _, topic := range broker.retainedUnder("liken/") {
			payload, _ := broker.retainedOn(topic)
			recorded.Messages[topic] = string(payload)
		}
		recorded.Log = strings.Split(strings.TrimSpace(log.String()), "\n")
	})
	recorded.After = map[string][]string{}
	for _, table := range recordedTables {
		recorded.After[table] = rowsAsText(t, db, table)
	}
	return recorded
}

// Every row of a table in the order of its key, each as the SQL of its
// values.
func rowsAsText(t *testing.T, db *sql.DB, table string) []string {
	t.Helper()
	columns, keys := namesOfColumns(t, db, table)
	quoted := make([]string, len(columns))
	for at, column := range columns {
		quoted[at] = "quote(" + column + ")"
	}
	rows, err := db.Query("SELECT " + strings.Join(quoted, " || ',' || ") + " FROM " + table + " ORDER BY " + strings.Join(keys, ", "))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	texts := []string{}
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			t.Fatal(err)
		}
		texts = append(texts, text)
	}
	return texts
}

// The columns of a table, and those of its key.
func namesOfColumns(t *testing.T, db *sql.DB, table string) (columns, keys []string) {
	t.Helper()
	rows, err := db.Query("SELECT name, pk FROM pragma_table_info(?) ORDER BY cid", table)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var key int
		if err := rows.Scan(&name, &key); err != nil {
			t.Fatal(err)
		}
		columns = append(columns, name)
		if key > 0 {
			keys = append(keys, name)
		}
	}
	return columns, keys
}

// The receivers of a run's webhooks. Each connection takes one request.
type recordedReceivers struct {
	mutex    sync.Mutex
	answers  map[string][]string
	requests map[string][]string
}

func (r *recordedReceivers) dial(_ context.Context, _, address string) (net.Conn, error) {
	host := strings.TrimSuffix(strings.TrimSuffix(address, ":80"), ":443")
	if len(r.answers[host]) == 0 {
		return nil, fmt.Errorf("connection refused")
	}
	near, far := net.Pipe()
	go r.serve(host, far)
	return near, nil
}

func (r *recordedReceivers) serve(host string, conn net.Conn) {
	defer conn.Close()
	var whole bytes.Buffer
	request, err := http.ReadRequest(bufio.NewReader(io.TeeReader(conn, &whole)))
	if err != nil {
		return
	}
	_, _ = io.Copy(io.Discard, request.Body)
	r.mutex.Lock()
	r.requests[host] = append(r.requests[host], whole.String())
	answers := r.answers[host]
	answer := answers[min(len(r.requests[host]), len(answers))-1]
	r.mutex.Unlock()
	status, location, moved := strings.Cut(answer, " ")
	code, _ := strconv.Atoi(status)
	head := fmt.Sprintf("HTTP/1.1 %d %s\r\nContent-Length: 0\r\nConnection: close\r\n", code, http.StatusText(code))
	if moved {
		head += "Location: " + location + "\r\n"
	}
	_, _ = io.WriteString(conn, head+"\r\n")
}

// An invented library after a walk, with the notes of a scan that saw
// another state of it.
type inventedLibrary struct {
	*rand.Rand
	rows   []string
	before map[string]videoState
	// The rows of the note of a rescan.
	noted map[string]any
}

func randomClose(seed uint64, kind string, titles int) recordedClose {
	library := &inventedLibrary{Rand: rand.New(rand.NewPCG(seed, 1)), before: map[string]videoState{}, noted: map[string]any{}}
	recorded := recordedClose{Environment: closeEnvironment(kind), Notes: map[string]string{}}
	for number := range titles {
		if kind == libraryKindSeries {
			library.addSeries(number)
		} else {
			library.addMovie(number)
		}
	}
	library.addNeighbors()
	library.addRuns()

	lists := [][]string{{factTrickplay}, {factTrickplay, factTitles}, {factAppearances, factTrickplay}, {factTitles, factAppearances}, {}}
	recorded.Environment[libraryWorkListsVariable] = strings.Join(pick(library.Rand, lists), ",")
	recorded.Environment[libraryWorkListLengthsVariable] = pick(library.Rand, []string{"", "trickplay=2", "titles=3,trickplay=1", "trickplay=x,titles=0"})
	recorded.Environment[librarySubtitleLanguagesVariable] = pick(library.Rand, []string{"", "en", "fr,en", "de"})
	recorded.Environment[libraryWebhooksVariable] = `["http://one.test/hook"]`
	recorded.Receivers = map[string][]string{"one.test": {"204"}}
	videos, _ := json.Marshal(library.before)
	recorded.Notes[videosBeforeNote] = string(videos)
	if library.IntN(2) == 0 {
		noted, _ := json.Marshal(library.noted)
		recorded.Notes[rowsBeforeNote] = string(noted)
		recorded.Notes[walkScopeNote] = pick(library.Rand, []string{walkFolders, walkFull})
	}
	recorded.Rows = library.rows
	return recorded
}

func pick[T any](random *rand.Rand, from []T) T { return from[random.IntN(len(from))] }

// A value as SQL.
func literal(value any) string {
	switch value := value.(type) {
	case nil:
		return "NULL"
	case string:
		return "'" + strings.ReplaceAll(value, "'", "''") + "'"
	case float64:
		text := strconv.FormatFloat(value, 'g', -1, 64)
		if !strings.ContainsAny(text, ".e") {
			text += ".0"
		}
		return text
	default:
		return fmt.Sprint(value)
	}
}

func (l *inventedLibrary) insert(table string, row map[string]any) {
	if _, held := row["library"]; !held {
		row["library"] = "house/films"
	}
	columns := slices.Sorted(maps.Keys(row))
	values := make([]string, len(columns))
	for at, column := range columns {
		values[at] = literal(row[column])
	}
	// Two of the same key can come up, and the first one stays.
	l.rows = append(l.rows, "INSERT OR IGNORE INTO "+table+" ("+strings.Join(columns, ", ")+") VALUES ("+strings.Join(values, ", ")+")")
}

var inventedBodies = []string{
	`{}`, ``, `not JSON`, `null`, `[1,2]`, `{"plot":"A survey <b>again</b> & again\u2028.","collection":"The Surveys"}`,
	`{"votes":123456789012345678901,"small":0.0000001,"large":1e21,"whole":3.0,"less":1e-6,"negative":-0.0,"many":[0.1,100000000000000000000,1.5e300]}`,
	`{"z":{"b":null,"a":[true,false,{}]},"a":"Øl \"quoted\" \\ / \u0007 \b\f\n\r\t é 東京 🎬","\u003ckey\u003e":""}`,
	`{"collection":"A Quiet <Trilogy>","plot":"","cast":[]}`, `{"collection":"The Surveys"} trailing`,
}

func (l *inventedLibrary) title(number int) map[string]any {
	title := pick(l.Rand, []string{"The Long Survey", "A Quiet Harbor", "Half-Light", "Øre & Ære <1>", "東京の夜"})
	row := map[string]any{"title": title, "sort_key": title, "released": pick(l.Rand, []string{"1982-05-01", "1999", "", "2004-02"}),
		"added": l.IntN(3) * (1700000000 + number), "art": pick(l.Rand, []string{"", "a/poster.jpg"}), "arts": pick(l.Rand, []string{`[]`, `["a/poster.jpg","a/fanart.jpg"]`, ``}),
		"body": pick(l.Rand, inventedBodies), "slug": "s" + strconv.Itoa(number), "nfo_facts": pick(l.Rand, []string{"", ",overview,"}),
		"content_rating": pick(l.Rand, []any{nil, "PG", ""}), "tagline": pick(l.Rand, []any{nil, "It is long."})}
	return row
}

func (l *inventedLibrary) addMovie(number int) {
	row := l.title(number)
	id := fmt.Sprintf("movie:tmdb:%d", 1000+number)
	folder := fmt.Sprintf("Film %d (1982)", number)
	row["id"], row["kind"], row["path"] = id, libraryKindMovies, folder
	row["set_id"] = pick(l.Rand, []string{"", "", "set:tmdb:5", "set:name:the-surveys", "set:name:" + strconv.Itoa(number)})
	row["rating"] = pick(l.Rand, []any{nil, 7.0, 6.85, 1e-7})
	l.insert("movies", row)
	l.addNames("movie", id, number)
	if l.IntN(3) == 0 {
		l.insert("genres", map[string]any{"item": id, "rank": 0, "genre": pick(l.Rand, []string{"Animation", "animation", "ANIMATION", "Drama"})})
	}
	l.insert("genres", map[string]any{"item": id, "rank": 1 + l.IntN(3), "genre": "Mystery & More"})
	l.addPeople(id)
	old := pick(l.Rand, []string{id, id, fmt.Sprintf("movie:path:film-%d", number)})
	for version := range l.IntN(4) {
		l.addVideo(fmt.Sprintf("%s/Film %d - %d.mkv", folder, number, version), old, id)
	}
}

func (l *inventedLibrary) addSeries(number int) {
	row := l.title(number)
	id := fmt.Sprintf("series:tvdb:%d", 1000+number)
	folder := fmt.Sprintf("Show %d", number)
	row["id"], row["kind"], row["path"] = id, libraryKindSeries, folder
	row["rating"] = pick(l.Rand, []any{nil, 8.25})
	l.insert("series", row)
	l.addNames("series", id, number)
	l.addPeople(id)
	old := pick(l.Rand, []string{id, id, fmt.Sprintf("series:path:film-%d", number)})
	if l.IntN(6) == 0 {
		l.addVideo(folder+"/Special.mkv", old, id)
	}
	for at := range l.IntN(9) {
		season, episode := 1+at/4, 1+at%4
		row := l.title(number)
		held := episodeID(id, season, episode)
		file := fmt.Sprintf("%s/Season %d/S%02dE%02d.mkv", folder, season, season, episode)
		row["id"], row["kind"], row["path"], row["series"], row["season"], row["episode"] = held, libraryKindSeries, file, id, season, episode
		l.insert("episodes", row)
		l.addVideo(file, episodeID(old, season, episode), held)
	}
}

func (l *inventedLibrary) addNames(scope, id string, number int) {
	for _, alias := range []string{id, fmt.Sprintf("%s:path:film-%d", scope, number), fmt.Sprintf("%s:imdb:tt%d", scope, 9000000+number)} {
		l.insert("aliases", map[string]any{"alias": alias, "item": id, "source": "provider"})
	}
	if l.IntN(3) == 0 {
		owner := pick(l.Rand, []string{"house/franchises", "house/films"})
		franchise := pick(l.Rand, []string{"franchise:name:saga", "franchise:name:gone"})
		l.insert("franchise_members", map[string]any{"library": owner, "franchise": franchise, "position": number, "kind": scope,
			"alias": fmt.Sprintf("%s:imdb:tt%d", scope, 9000000+number), "timed": 1, "time_from": -32.5, "time_to": 3.0, "universes": `["Prime"]`})
	}
}

func (l *inventedLibrary) addPeople(id string) {
	for billing := range l.IntN(4) {
		l.insert("credits", map[string]any{"item": id, "billing": billing, "name": "Ada Example", "part": "actor", "role": `The "Surveyor"`,
			"contributor": pick(l.Rand, []string{"", ".contributors/Ada Example", ".contributors/Nobody"})})
	}
	for at := range l.IntN(3) {
		l.insert("trailers", map[string]any{"item": id, "provider": pick(l.Rand, []string{"tmdb", "peertube"}), "key": strconv.Itoa(at),
			"url": "https://example.org/watch?v=1&t=2", "official": l.IntN(2), "published": "2001-01-01"})
	}
}

// One video with everything that belongs to it, and what the scan noted of it
// before the walk, under the id it had then.
func (l *inventedLibrary) addVideo(path, old, id string) {
	duration := pick(l.Rand, []int{0, 1500000, 3000000, 5400000, 7200001})
	share := func() int { return int(float64(duration) * l.Float64() * 1.05) }
	maybe := func(value int) int {
		if l.IntN(3) > 0 {
			return 0
		}
		return value
	}
	state := videoState{Size: int64(100 + l.IntN(3)), Modified: int64(1700000000 + l.IntN(2))}
	opening := maybe(share() / 3)
	l.insert("files", map[string]any{"path": path, "container": "mkv", "video_codec": "h264", "audio_codec": "aac", "size_bytes": state.Size,
		"duration_ms": duration, "present": 1, "type": fileTypeVideo, "role": pick(l.Rand, []string{fileRolePrimary, fileRolePrimary, fileRolePrimary, "extra"}),
		"modified": state.Modified, "probed": state.Modified, "arrived": pick(l.Rand, []int{0, 5, 5, 9}), "trickplay": pick(l.Rand, []string{"", "", "x.trickplay"}),
		"credits_chapter_ms": maybe(share()), "intro_chapter_start_ms": opening, "intro_chapter_end_ms": opening + maybe(60000),
		"faceless_tail_ms": maybe(duration - 100000 - l.IntN(400000)), "events": pick(l.Rand, []any{nil, 0})})
	l.insert("file_items", map[string]any{"path": path, "item": id})
	for ordinal := range l.IntN(3) {
		l.insert("streams", map[string]any{"path": path, "ordinal": ordinal, "kind": pick(l.Rand, []string{"video", "audio"}), "codec": "h264",
			"title": "Comment <ary>", "events": pick(l.Rand, []any{nil, 12})})
	}
	for range l.IntN(6) {
		edge := func() any {
			if l.IntN(6) == 0 {
				return nil
			}
			return share()
		}
		l.insert("marks", map[string]any{"path": path, "ordinal": l.IntN(8), "start_ms": edge(), "end_ms": edge(), "source": pick(l.Rand, []string{"introdb", "theintrodb"}),
			"kind": pick(l.Rand, []string{"credits", "credits", "intro", "preview", "recap", "post-credits"}), "confidence": pick(l.Rand, []any{nil, 0.5, 1.0})})
	}
	for _, ordinal := range []int{-1, -2, -4} {
		if l.IntN(3) == 0 {
			l.insert("marks", map[string]any{"path": path, "ordinal": ordinal, "kind": "credits", "start_ms": share(), "source": "estimate"})
		}
	}
	if l.IntN(4) == 0 {
		l.insert("marks", map[string]any{"path": path, "ordinal": -3, "kind": "credits-placement", "start_ms": share(), "source": markSourceTitles,
			"confidence": pick(l.Rand, []any{nil, 0.59, 0.6, 0.9})})
	}
	for range l.IntN(3) {
		l.addSubtitle(path, id, duration)
	}
	l.noteVideo(path, old, state)
}

func (l *inventedLibrary) addSubtitle(video, id string, duration int) {
	dialogue := subtitleDialogue{First: int64(l.IntN(200000))}
	at := dialogue.First
	for at < int64(duration)-200000 {
		start := at + int64(l.IntN(1500000))
		at = start + 30000 + int64(l.IntN(120000))
		dialogue.Gaps = append(dialogue.Gaps, timeSpan{Start: start, End: at})
	}
	dialogue.Last = at + int64(l.IntN(200000))
	column := pick(l.Rand, []string{dialogue.column(), dialogue.column(), dialogue.column(), "", "{"})
	path := strings.TrimSuffix(video, ".mkv") + pick(l.Rand, []string{".en.srt", ".fr.srt", ".en.forced.srt", ".srt"})
	l.insert("files", map[string]any{"path": path, "type": fileTypeSubtitle, "language": pick(l.Rand, []string{"en", "fr", ""}),
		"role": pick(l.Rand, []string{fileRoleFull, "forced", "sdh"}), "dialogue": column, "modified": 1700000000, "probed": 1700000000})
	l.insert("file_items", map[string]any{"path": path, "item": id})
}

// The video as the scan saw it: the same, another file at the path, or not
// there. Another video of the item can have been there too.
func (l *inventedLibrary) noteVideo(path, old string, state videoState) {
	state.Items = []string{old}
	switch l.IntN(5) {
	case 0:
		return
	case 1:
		state.Size++
	case 2:
		state.Modified--
	}
	l.before[path] = state
	if l.IntN(2) == 0 {
		l.noted[path] = map[string]any{"row": map[string]any{"path": path, "size_bytes": state.Size, "body": map[string]any{"b": 1.5, "a": "<"}},
			"streams": []any{map[string]any{"ordinal": 0, "codec": "h264"}}, "marks": []any{}}
	}
	if l.IntN(5) == 0 {
		gone := videoState{Size: 9, Modified: 8, Items: []string{old}}
		l.before[path+".gone.mkv"] = gone
		if l.IntN(2) == 0 {
			l.noted[path+".gone.mkv"] = map[string]any{"row": map[string]any{"path": path}, "streams": nil, "other": 1}
		}
	}
}

// Rows of another library under the same names, and of the people and the
// franchises that the titles name.
func (l *inventedLibrary) addNeighbors() {
	l.insert("movies", map[string]any{"library": "house/others", "id": "movie:tmdb:1000", "set_id": "set:tmdb:5", "title": "Another"})
	l.insert("files", map[string]any{"library": "house/others", "path": "Film 0 (1982)/Film 0 - 0.mkv", "type": fileTypeVideo, "role": fileRolePrimary, "duration_ms": 5400000})
	l.insert("file_items", map[string]any{"library": "house/others", "path": "Film 0 (1982)/Film 0 - 0.mkv", "item": "movie:tmdb:1000"})
	l.insert("marks", map[string]any{"library": "house/others", "path": "Film 0 (1982)/Film 0 - 0.mkv", "ordinal": -1, "kind": "credits", "start_ms": 1, "source": "estimate"})
	l.insert("marks", map[string]any{"library": "house/others", "path": "Film 0 (1982)/Film 0 - 0.mkv", "ordinal": -3, "kind": "credits-placement", "start_ms": 1, "source": markSourceTitles})
	l.insert("marks", map[string]any{"path": "nobody.mkv", "ordinal": -2, "kind": "intro", "start_ms": 1, "source": "estimate"})
	l.insert("contributors", map[string]any{"path": ".contributors/Ada Example", "name": "Ada Example", "born": "1970"})
	l.insert("franchises", map[string]any{"library": "house/franchises", "id": "franchise:name:saga", "title": "Example Saga", "body": `{"universe":"Prime"}`})
	l.insert("sets", map[string]any{"id": "set:tmdb:77", "title": "Gone"})
	l.insert("sets", map[string]any{"id": "set:tmdb:5", "title": "Earlier", "added": 4})
	l.insert("sets", map[string]any{"library": "house/others", "id": "set:tmdb:77", "title": "Theirs"})
}

// Earlier runs and their counts. A synctest bubble begins at 2000-01-01.
func (l *inventedLibrary) addRuns() {
	const now = 946684800
	l.insert("runs", map[string]any{"worker": workerScan, "job": "films-walk-1", "started": now - 90, "finished": now - 60})
	l.insert("runs", map[string]any{"worker": workerEnrich, "job": "films-walk-0", "started": now - 999, "finished": now - 900, "failure": "earlier"})
	for _, started := range []int{now - 2*86400 - 1, now - 2*86400, now - 5} {
		for _, worker := range []string{workerEnrich, workerScan} {
			l.insert("tallies", map[string]any{"worker": worker, "job": "films-walk-0", "started": started, "container": "art", "metric": "m", "value": 1.0})
		}
	}
}
