package main

// What these tests prove: the answers in programs/testdata/franchises are
// those of this program: the rows that a walk makes of a franchise.yaml, or
// that it refuses the file, and what the fetch of the art asks for and
// writes. RECORD=1 writes them.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
)

// What a walk makes of one file.
type recordedFranchise struct {
	File string `json:"file"`
	// Whether the walk takes it.
	Held    bool     `json:"held"`
	Title   string   `json:"title,omitempty"`
	SortKey string   `json:"sortKey,omitempty"`
	Slug    string   `json:"slug,omitempty"`
	Body    string   `json:"body,omitempty"`
	Members []string `json:"members,omitempty"`
	Runs    []string `json:"runs,omitempty"`
	// The addresses of the art by the names of the files.
	Art []string `json:"art,omitempty"`
}

// The changes of the whole file, each of one place.
var franchiseChanges = [][2]string{
	{"", ""}, {"name: Example Saga", "name: \"\""}, {"name: Example Saga", "name:"}, {"name: Example Saga", "name: 1984"}, {"name: Example Saga", "name: The Øre: Saga"},
	{"name: Example Saga", "name: [a]"}, {"name: Example Saga", "name: {a: b}"}, {"name: Example Saga", "name: true"}, {"name: Example Saga", "name: The \"Saga\" <1> & more"},
	{"name: Example Saga", "name: |\n  Example\n  Saga"}, {"name: Example Saga", "name: a\nname: b"}, {"name: Example Saga", "? name\n: Example"},
	{"universe: Prime", "galaxy: Prime"}, {"universe: Prime", "universe:"}, {"universe: Prime", "Universe: Prime"}, {"universe: Prime", "universe: ~"}, {"universe: Prime", "1: Prime"},
	{"sources:\n  - https://example.com/example-saga-timeline", "sources: []"}, {"sources:\n  - https://example.com/example-saga-timeline", "sources: one"},
	{"sources:\n  - https://example.com/example-saga-timeline", "sources: [one, , two]"}, {"sources:\n  - https://example.com/example-saga-timeline", "sources: [one, null, 2, 2.50, 1999-01-01]"},
	{franchiseCalendarBlock, ""}, {franchiseCalendarBlock, "calendar:\n"}, {"unit: years", "unit: days"}, {"unit: years", "unit: parsecs"}, {"  unit: years\n", ""}, {"before: BF", "before: 1.50"},
	{"before: BF", "until: BF"}, {"from: -5", "from: -5.25"}, {"from: -5", "from: 0x10"}, {"from: -5", "from: 1e3"}, {"from: -5", "from: 010"}, {"from: -5", "from: 1_000"}, {"from: -5", "from: .5"},
	{"from: -5", "from: .inf"}, {"from: -5", "from: 'five'"}, {"from: -5", "from: '5'"}, {"from: -5", "from:"}, {"from: -5", "from: 18446744073709551615"}, {"from: -5", "from: 0b101"}, {"from: -5", "from: +7"},
	{"    from: -5\n", ""}, {"    to: 5\n", ""}, {"  - name: The First Age\n    from", "  - from"}, {"name: The First Age", "name: null"}, {"eras:\n", "eras:\n  - null\n"}, {"eras:\n", "eras:\n  -\n"},
	{franchiseOrderBlock, "order: []\n"}, {franchiseOrderBlock, ""}, {franchiseOrderBlock, "order: {movie: tmdb:1}\n"}, {franchiseOrderBlock, "order:\n  - movie: tmdb:1\n"}, {franchiseOrderBlock, "order: [{movie: 'tmdb:1'}, null]\n"},
	{"movie: tmdb:1201", "movie: 1201"}, {"movie: tmdb:1201", "movie: TMDB:1201"}, {"movie: tmdb:1201", "movie: tmdb:12 01"}, {"movie: tmdb:1201", "movie: \"tmdb:1201\\n\""}, {"movie: tmdb:1201", "movie: imdb:tt12-0_1"}, {"movie: tmdb:1201", "movie: tmdb:é"},
	{"movie: tmdb:1201", "movie: \"\""}, {"movie: tmdb:1201", "movie: 12:30"}, {"movie: tmdb:1201", "movie: 1:30:00"}, {"series: tvdb:810001", "series: tvdb:810001\n    movie: tmdb:1"},
	{"title: \"Example Saga: Part I\"", "title: Part 1: one"}, {"title: \"Example Saga: Part I\"", "title: 'It''s'"}, {"title: \"Example Saga: Part I\"", "title: !!str 7"}, {"title: \"Example Saga: Part I\"", "title: >-\n      folded\n      text"},
	{"title: \"Example Saga: Part I\"", "title: \"\\u00e9\\x41\\t\""}, {"title: \"Example Saga: Part I\"", "title: yes"}, {"title: \"Example Saga: Part I\"", "title: # nothing"}, {"title: \"Example Saga: Part I\"", "title: !odd x"},
	{"released: 1999-06-18", "released: 1999"}, {"released: 1999-06-18", "released: 1999-06"}, {"released: 1999-06-18", "released: 1999-13"}, {"released: 1999-06-18", "released: 1999-00"}, {"released: 1999-06-18", "released: 1999-06-32"},
	{"released: 1999-06-18", "released: 1999-06-00"}, {"released: 1999-06-18", "released: 1999-02-31"}, {"released: 1999-06-18", "released: 99"}, {"released: 1999-06-18", "released: 1999-6-18"}, {"released: 1999-06-18", "released: '1999-06-18 '"},
	{"released: 1999-06-18", "released: 1999-06-18T00:00:00Z"}, {"released: 1999-06-18", "released: 0000"}, {"released: 1999-06-18", "released: \"1999\\n\""}, {"released: 1999-06-18", "released: ١٩٩٩"}, {"released: 1999-06-18", "released:"},
	{"time: { from: -32, to: -32 }", "time: { from: -32 }"}, {"time: { from: -32, to: -32 }", "time: { to: -32 }"}, {"time: { from: -32, to: -32 }", "time: {}"}, {"time: { from: -32, to: -32 }", "time:"}, {"time: { from: -32, to: -32 }", "time: [1, 2]"},
	{"time: { from: -32, to: -32 }", "time: { from: 1.5, to: 0.1 }"}, {"time: { from: -32, to: -32 }", "time: { from: 1, to: 2, until: 3 }"}, {"time: { from: -32, to: -32 }", "time: { from: 1, to: 2, from: 3 }"},
	{"universes: [Prime, Mirror-7]", "universes: []"}, {"universes: [Prime, Mirror-7]", "universes: [\"\"]"}, {"universes: [Prime, Mirror-7]", "universes: [Prime, <Mirror> & \"7\", é]"}, {"universes: [Prime, Mirror-7]", "universes: Prime"}, {"universes: [Prime, Mirror-7]", "universes: [~, A]"},
	{"universes: [Prime, Mirror-7]", "seasons: [{season: 1}]"}, {"universes: [Prime, Mirror-7]", "seasons: []"}, {"universes: [Prime, Mirror-7]", "note: a note"}, {"universes: [Prime, Mirror-7]", "art: {}"},
	{"- season: 1\n", "- season: 0\n"}, {"- season: 1\n", "- season: -1\n"}, {"- season: 1\n", "- note: nothing\n"}, {"- season: 1\n", "- season: one\n"}, {"- season: 1\n", "- season: 1.0\n"}, {"- season: 1\n", "- season: 1.9\n"}, {"- season: 1\n", "- season: '1'\n"},
	{"- season: 1\n", "- season:\n"}, {"- season: 1\n", "- season: 1\n        time: { from: 1 }\n"}, {"- season: 1\n", "- season: 1\n        time: { from: 1, to: 2 }\n"}, {"- season: 1\n", "- season: 99999999999999999999\n"}, {"- season: 1\n", "- season: 1\n        episodes: []\n"},
	{"S03E01,", "S3E1,"}, {"S03E01,", "s03e01,"}, {"S03E01,", "S003E0100,"}, {"S03E01,", "S04E01,"}, {"S03E01,", "S03E01-E05,"}, {"S03E01,", "S03E01-S04E05,"}, {"S03E01,", "S03E05-S03E01,"}, {"S03E01,", "S03E05-S03E05,"}, {"S03E01,", "3x01,"}, {"S03E01,", "S00E00,"},
	{"S03E01,", "'S03E01\n',"}, {"S03E01,", "S99999999999999999999E01,"}, {"S03E01,", "S03E03,"}, {"S03E01,", "null,"},
	{"order:\n", "art:\n  poster: https://art.example/p.jpg\norder:\n"}, {"order:\n", "art:\n  poster: http://art.example/p.jpg\norder:\n"}, {"order:\n", "art:\n  Poster: https://art.example/p.jpg\norder:\n"}, {"order:\n", "art:\n  thumb: https://art.example/p.jpg\norder:\n"},
	{"order:\n", "art: {banner: 'https://', logo: 'https://a b', landscape: 'https://a/l', fanart: 'https://a/f', poster: 'https://a/p'}\norder:\n"}, {"order:\n", "art:\n  poster:\norder:\n"}, {"order:\n", "art:\norder:\n"}, {"order:\n", "art: [a]\norder:\n"},
	{"order:\n", "---\norder:\n"}, {"name: Example Saga", "---\nname: Example Saga"}, {"name: Example Saga", "\ufeffname: Example Saga"}, {"name: Example Saga", "%YAML 1.1\n---\nname: Example Saga"}, {"name: Example Saga", "%YAML 1.2\n---\nname: Example Saga"},
	{"name: Example Saga", "\tname: Example Saga"}, {"name: Example Saga", "name: Example Saga\x00"}, {"name: Example Saga", "name: Example Saga\x07"}, {"name: Example Saga", "name: \"Example\xff\""}, {"name: Example Saga\n", "name: Example Saga\r\n"}, {"name: Example Saga", "name: 'Example"},
	{"universe: Prime", "universe: &home Prime"}, {"universes: [Prime, Mirror-7]", "universes: &all [Prime, Mirror-7]\n  - movie: tmdb:7\n    universes: *all"}, {"universes: [Prime, Mirror-7]", "universes: *none"},
	{"- season: 1\n", "- &one\n        season: 1\n      - *one\n"}, {"- season: 1\n", "- &one\n        season: 1\n        note: n\n      - <<: *one\n        note: more\n"}, {"- season: 1\n", "- &one\n        season: 1\n      - <<: [*one]\n        season: 2\n"},
	{"- season: 1\n", "- <<: {season: 4}\n"}, {"- season: 1\n", "- <<: 4\n"}, {"- season: 1\n", "- &one\n        season: 1\n        episodes: [S01E01]\n      - <<: [{season: 8}, *one]\n"},
}

// Whole files of other forms.
var franchiseFiles = []string{
	"", "   \n", "# nothing\n", "---\n", "---\n...\n", "~\n", "[]\n", "name\n", "{}\n", "{name: A, order: [{movie: tmdb:1}]}\n", "name: A\norder:\n- series: tvdb:5\n  seasons:\n  - season: 2\n", "{\"name\":\"A\",\"order\":[{\"movie\":\"tmdb:1\"}]}",
	"name: A\norder: [{movie: tmdb:1}]\n---\nname: B\n", "name: A\norder: [{movie: tmdb:1}]\n---\nname: [\n", "name: A\norder: [{movie: tmdb:1}]\n...\nrest: [\n", "name: A\norder: [{movie: tmdb:1}]\n]\n", "name: A\n  order: b\n",
	"name: A\norder:\n  - movie: tmdb:1\n   - movie: tmdb:2\n", "!!map {name: A, order: [{movie: tmdb:1}]}\n", "null: x\nname: A\norder: [{movie: tmdb:1}]\n",
}

func TestTheRecordedFranchisesAreCurrent(t *testing.T) {
	files := slices.Clone(franchiseFiles)
	for _, change := range franchiseChanges {
		files = append(files, string(franchiseFileWith(t, change[0], change[1])))
	}
	recorded := make([]recordedFranchise, 0, len(files))
	for _, file := range files {
		checkout := franchiseCheckout(t, map[string]string{"Example Saga/franchise.yaml": file})
		result := walkFranchises(checkout, t.TempDir(), "house/franchises")
		if result.readError {
			t.Fatal(result.readFailures)
		}
		answer := recordedFranchise{File: strings.ToValidUTF8(file, "\ue000"), Held: len(result.franchises) == 1}
		if answer.Held {
			row := result.franchises[0]
			if row.Id != "franchise:name:example-saga" || row.Path != "Example Saga" || row.Kind != libraryKindFranchises || row.Art != "" || row.Arts != nil {
				t.Errorf("the row is %+v", row)
			}
			body, _ := json.Marshal(row.Body)
			answer.Title, answer.SortKey, answer.Slug, answer.Body = row.Title, row.SortKey, row.Slug, string(body)
			parsed, _ := parseFranchiseFile([]byte(file))
			for _, link := range parsed.artLinks() {
				answer.Art = append(answer.Art, link.Base+" "+link.URL)
			}
		}
		for _, member := range result.franchiseMembers {
			answer.Members = append(answer.Members, fmt.Sprintf("%d %s %s %q %q %d %d %v %v %s", member.Position, member.Kind, member.Alias, member.Title,
				member.Released, member.ReleaseYear, member.Timed, member.TimeFrom, member.TimeTo, member.Universes))
		}
		for _, run := range result.franchiseRuns {
			answer.Runs = append(answer.Runs, fmt.Sprintf("%d %d %d", run.Position, run.Season, run.Episode))
		}
		recorded = append(recorded, answer)
	}
	keepRecorded(t, "franchises/files.json", recorded)
}

// One fetch of the art of one franchise: what was there, what the host
// answers, and what came of it.
type recordedFetch struct {
	File  string            `json:"file"`
	Files map[string]string `json:"files"`
	// The status, the Content-Type, and the body of each answer by its path.
	// A status with an address after it is a redirect.
	Answers map[string][3]string `json:"answers"`

	Requests []string          `json:"requests"`
	After    map[string]string `json:"after"`
	Log      []string          `json:"log"`
	Wrote    int               `json:"wrote"`
}

func TestTheRecordedFetchesOfArtAreCurrent(t *testing.T) {
	file := func(art string) string { return "name: Kestrel\nart:\n" + art + "order:\n  - movie: tmdb:1101\n" }
	ledger := "items:\n    - path: poster\n      source: https://art.test/p\n      written: 2026-01-02T03:04:05Z\n"
	all := file("  banner: https://art.test/b\n  poster: https://art.test/p?size=1\n  logo: https://art.test/l\n  fanart: https://art.test/f\n  landscape: https://art.test/t\n")
	poster := file("  poster: https://art.test/p\n")
	image := [3]string{"200", "image/jpeg", "the image"}
	cases := map[string]recordedFetch{
		"all":       {File: all, Answers: map[string][3]string{"/b": image, "/p": {"200", "image/png; charset=binary", "png"}, "/l": {"200", " image/png ", ""}, "/f": {"404", "image/jpeg", "gone"}, "/t": {"200", "image/webp", "webp"}}},
		"again":     {File: poster, Files: map[string]string{"poster.jpg": "held", ".liken/art.yaml": ledger}},
		"changed":   {File: file("  poster: https://art.test/new\n"), Files: map[string]string{"poster.jpg": "held", ".liken/art.yaml": ledger}, Answers: map[string][3]string{"/new": {"200", "image/png", "other"}}},
		"the owner": {File: poster, Files: map[string]string{"poster.png": "mine"}, Answers: map[string][3]string{"/p": image}},
		"gone":      {File: poster, Files: map[string]string{".liken/art.yaml": ledger}, Answers: map[string][3]string{"/p": image}},
		"broken":    {File: poster, Files: map[string]string{".liken/art.yaml": "items: ["}, Answers: map[string][3]string{"/p": image}},
		"moved":     {File: poster, Answers: map[string][3]string{"/p": {"302 /q", "", ""}, "/q": image}},
		"refused":   {File: "name: Kestrel\nart:\n  poster: https://art.test/p\n", Answers: map[string][3]string{"/p": image}},
		"upper":     {File: poster, Answers: map[string][3]string{"/p": {"200", "Image/JPEG", "x"}}},
		"no type":   {File: poster, Answers: map[string][3]string{"/p": {"200", "", "x"}}},
	}
	recorded := map[string]recordedFetch{}
	for name, one := range cases {
		synctest.Test(t, func(t *testing.T) {
			checkout, claim := franchiseCheckout(t, map[string]string{"Kestrel/franchise.yaml": one.File}), t.TempDir()
			for path, text := range one.Files {
				target := filepath.Join(claim, "Kestrel", path)
				if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(target, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			fetch := franchiseArtFetch{
				client: &http.Client{Transport: &http.Transport{DialTLSContext: one.dial, DisableKeepAlives: true}},
				writer: newVolumeWriter("scan-1"),
				log:    func(format string, args ...any) { one.Log = append(one.Log, fmt.Sprintf(format, args...)) },
			}
			one.Wrote = fetch.fetchAll(t.Context(), checkout, claim)
			one.After = map[string]string{}
			err := filepath.WalkDir(claim, func(path string, entry os.DirEntry, err error) error {
				if err == nil && !entry.IsDir() {
					text, _ := os.ReadFile(path)
					one.After[relativePath(claim, path)] = string(text)
				}
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
		})
		recorded[name] = one
	}
	if len(recorded) != len(slices.Collect(maps.Keys(cases))) {
		t.Fatal("a case is missing")
	}
	keepRecorded(t, "franchises/art.json", recorded)
}

func (r *recordedFetch) dial(context.Context, string, string) (net.Conn, error) {
	near, far := net.Pipe()
	go func() {
		defer far.Close()
		var whole bytes.Buffer
		request, err := http.ReadRequest(bufio.NewReader(io.TeeReader(far, &whole)))
		if err != nil {
			return
		}
		r.Requests = append(r.Requests, whole.String())
		answer := r.Answers[request.URL.Path]
		status, location, _ := strings.Cut(answer[0], " ")
		_, _ = fmt.Fprintf(far, "HTTP/1.1 %s Status\r\nContent-Length: %d\r\nConnection: close\r\nContent-Type: %s\r\nLocation: %s\r\n\r\n%s", status, len(answer[2]), answer[1], location, answer[2])
	}()
	return near, nil
}
