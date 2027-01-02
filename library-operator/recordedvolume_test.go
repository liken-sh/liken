package main

import (
	"bytes"
	"encoding/json"
	goflag "flag"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

// The Rust crate in volume/ reads and writes the same files as this program. Its
// tests read these answers of this program.
const recordedYAML = "volume/testdata/yaml.json"

var writeVolume = goflag.Bool("write-volume", false, "write volume/testdata again")

// yamlCase is one file, and what this program writes after it read the file.
type yamlCase struct {
	Name    string `json:"name"`
	File    string `json:"file"`
	In      string `json:"in"`
	Out     string `json:"out"`
	Refused bool   `json:"refused,omitempty"`
}

func answerYAML(file, in string) (string, error) {
	var value any
	switch file {
	case "ledger":
		value = &likenLedger{}
	case "contributor":
		value = &contributorFile{}
	case "billing":
		value = &billingFile{}
	}
	if err := yaml.Unmarshal([]byte(in), value); err != nil {
		return "", err
	}
	out, err := yaml.Marshal(value)
	return string(out), err
}

// fill gives every field of a value something of its own, so a field that a
// reader drops changes the file.
func fill(value reflect.Value, count *int) {
	*count++
	switch value.Kind() {
	case reflect.Struct:
		if value.Type() == reflect.TypeFor[time.Time]() {
			value.Set(reflect.ValueOf(time.Unix(1_700_000_000+int64(*count), 250_000_000).UTC()))
			return
		}
		for at := range value.NumField() {
			fill(value.Field(at), count)
		}
	case reflect.Pointer:
		value.Set(reflect.New(value.Type().Elem()))
		fill(value.Elem(), count)
	case reflect.Slice:
		value.Set(reflect.MakeSlice(value.Type(), 2, 2))
		for at := range value.Len() {
			fill(value.Index(at), count)
		}
	case reflect.Map:
		value.Set(reflect.MakeMap(value.Type()))
		for range 2 {
			key, entry := reflect.New(value.Type().Key()).Elem(), reflect.New(value.Type().Elem()).Elem()
			fill(key, count)
			fill(entry, count)
			value.SetMapIndex(key, entry)
		}
	case reflect.String:
		value.SetString(fmt.Sprintf("text %d", *count))
	case reflect.Bool:
		value.SetBool(true)
	case reflect.Int, reflect.Int64:
		value.SetInt(int64(*count))
	case reflect.Float32, reflect.Float64:
		value.SetFloat(float64(*count) + 0.1)
	}
}

func written(t *testing.T, value any) string {
	t.Helper()
	out, err := yaml.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// Each text goes to every kind of place that a text can have in a file.
var recordedTexts = []string{
	"", " ", "a", "two words", " leading", "trailing ", "a  b", "é", "東京", "🎬 film", "a\u00a0b", "\ufefftext",
	"null", "Null", "~", "true", "False", "yes", "No", "on", "y", "N", "Yes, please", "nullable",
	"1", "-1", "+1", "0", "007", "0x1f", "0b11", "0o17", "089", "1_000", "1.5", "1.", ".5", "1e3", "1E-3", ".inf", "-.INF", ".nan",
	"1.2.3", "1:30", "12:30:45", "1:99", "18446744073709551615", "99999999999999999999", "9223372036854775808", "-9223372036854775808",
	"2024-05-01", "2024-5-1", "2024-05-01T10:00:00Z", "2024-05-01 10:00:00", "2024-05-01x", "2024-13-01", "-", "--", "---", "--- a", "...", "...a",
	"- a", "-a", "? a", "?a", "?", ": a", ":a", ":", "a: b", "a:b", "a:", "a #b", "a#b", "#a", "a, b", ",a", "[a]", "a]", "{a}", "a}", "a{b",
	"&a", "*a", "!a", "|a", ">a", "'a'", "it's", "\"a\"", "say \"a\"", "%a", "@a", "`a`", "a\\b", "=", "a=b", "$a",
	"a\tb", "\ta", "a\rb", "a\x00b", "a\x07\x08\x0b\x0c\x1b", "a\x7fb", "a\u0085b", "a\ufffeb", "a\ufffdb", "a\ufeffb",
	"one\ntwo", "one\ntwo\n", "one\n\ntwo", "one\ntwo\n\n", "one\n  two", "one\ttab\ntwo", "one \ntwo", "one\ntwo ", "a: b\n- c", "# a\nb",
	"one\n🎬", "\none", " one\ntwo", "\n", "one\n\n\n", "https://example.org/a?b=c&d=e#f", "/films/A (1927)/A.mkv", "tt0017136", "S01E02", "A: The \"B\" & 'C'",
	strings.Repeat("long ", 60) + "end", "a" + strings.Repeat("b", 200),
}

// This program writes these ids with no quotes, and reads each back as a
// date or as no number. The Rust crate keeps their text, so they aren't
// recorded.
var changedIDs = []string{".inf", "-.INF", ".nan", "2024-05-01", "2024-5-1"}

func textEverywhere(text string) likenLedger {
	rating := titleRating{Value: 7.5}
	id := text
	if slices.Contains(changedIDs, id) {
		id = "another"
	}
	return likenLedger{
		Items: []likenItem{{Path: text, Provider: providerNames{text}, ID: providerIDs{"tmdb": id, "imdb": "tt1"}, Rating: &rating,
			Candidates: []likenCandidate{{ID: providerIDs{"x": "1"}, Title: text, Receipt: map[string]string{"year": text}}}, Tagline: text}},
		Appearances: []appearancesEntry{{Path: text, Gallery: []appearancesPerson{{Name: text, Contributor: "a"}}}},
		Attempts:    []likenAttempt{{Path: "a", Provider: providerNames{text, "b"}, Languages: []string{text, "en"}, Reason: text}},
	}
}

var recordedNumbers = []float64{0, 1, -1, 0.1, 5400.25, 999999, 1000000, 1234567, 7261.583, 0.0001, 0.00001, 1e20, 1e21, 1e22, 1.5e300, 5e-324, 1.0 / 3, 123456789.125}

var recordedTimes = []string{"at: 2026-05-01T20:00:00Z", "at: 2026-05-01T20:00:00.120Z", "at: 2026-05-01T20:00:00.1234567891Z", "at: 2026-05-01T20:00:00+02:00",
	"at: 2026-05-01T20:00:00-05:30", "at: 2026-5-1T2:3:4Z", "at: 2026-05-01t20:00:00Z", "at: 2026-05-01 20:00:00", "at: 2026-05-01 20:00:00.5",
	"at: 2026-05-01", "at: \"2026-05-01T20:00:00Z\"", "at: \"2026-05-01\"", "at:", "at: null", "at: soon", "at: 7", "at: 2026-02-30", "at: 2026-05-01T25:00:00Z",
	"at: 2026-05-01T20:00Z", "at: [2026-05-01]", "at: 2026-05-01T20:00:00+00:00", "at: 2026-05-01 20:00:00 +02:00"}

// What a person can write by hand in a ledger.
var editedLedgers = []string{
	"", "\n", "# only a comment\n", "null\n", "{}\n", "---\nitems: []\n", "---\n---\n", "items:\n", "items: []\n", "items: [{path: a}, {path: b}]\n", "[]\n", "text\n", "items: text\n", "items: {path: a}\n",
	"items:\n- path: a\n- path: b\n", "items:\n  - path: a # why\n\n  # and\n  - path: 'b'\n", "attempts:\n  - {at: 2026-05-01T20:00:00Z, result: found, path: a}\n",
	"items:\n  - path: a\n    path: b\n", "items:\n  - path: a\nitems:\n  - path: b\n", "unknown: {a: 1, a: 2}\nitems:\n  - path: a\n    more: [1, 2]\n",
	"items:\n  - path: >\n      folded\n      text\n    tagline: |\n      one\n      two\n", "items:\n  - path: \"a\\tb\\u00e9\"\n", "items:\n  - path: plain\n      over two lines\n",
	"items:\n  - path: 12\n    tagline: 1.50\n    show: true\n    reason: 2026-05-01\n", "items:\n  - ~\n  - path: a\n  -\n", "items:\n  - path: ~\n    provider: ~\n    id: ~\n    rating: ~\n",
	"items:\n  - path: a\n    provider: [tmdb, imdb]\n", "items:\n  - path: a\n    provider: [tmdb]\n", "items:\n  - path: a\n    provider: 7\n", "items:\n  - path: a\n    provider: {a: b}\n", "items:\n  - path: a\n    provider: []\n", "items:\n  - path: a\n    provider: [~, a]\n",
	"items:\n  - path: a\n    id: {tmdb: 12, imdb: tt1, tvdb: \"34\"}\n", "items:\n  - path: a\n    id:\n      tmdb: 12\n", "items:\n  - path: a\n    id: {tmdb: 007, a: 1.50, b: true, c: ~, d: 12345678.5, e: 0x10, f: 1_000}\n", "items:\n  - path: a\n    id: [1]\n", "items:\n  - path: a\n    id: {a: 1, a: 2}\n",
	"items:\n  - path: a\n    rating: {value: 7}\n", "items:\n  - path: a\n    rating: {value: 7.10, votes: 1_200}\n", "items:\n  - path: a\n    rating: {value: \"7\"}\n", "items:\n  - path: a\n    rating: {value: 7, votes: 3.9}\n", "items:\n  - path: a\n    rating: {value: .inf}\n", "items:\n  - path: a\n    rating: {value: 7, votes: many}\n", "items:\n  - path: a\n    rating: {}\n", "items:\n  - path: a\n    rating: 7\n",
	"items:\n  - path: a\n    candidates:\n      - title: b\n        year: 1927\n      - id: {tmdb: 1}\n        receipt: {b10: x, b9: y, B: z, a_1: w, a1: v, year: ~}\n",
	"titles:\n  - {title: a, original: yes}\n  - {title: b, original: True}\n  - {title: c, original: off}\n", "titles:\n  - {title: a, original: 1}\n", "titles:\n  - {title: a, original: \"yes\"}\n", "titles:\n  - {title: a, original: \"true\"}\n", "titles:\n  - {title: a, original: maybe}\n",
	"keywords:\n  - name: a\n", "keywords:\n  - name: a\n    provider: []\n    removed: true\n", "credits:\n  - name: a\n    order: 0x10\n", "credits:\n  - name: a\n    order: 1e2\n", "credits:\n  - name: a\n    order: 99999999999999999999\n", "credits:\n  - name: a\n    order: 18446744073709551615\n", "credits:\n  - name: a\n    order: -3\n", "credits:\n  - name: a\n    order: 010\n",
	"marks:\n  - {path: a, kind: intro, start: 0, source: x}\n  - {path: a, kind: intro, end: ~, source: x}\n", "probes:\n  - path: a\n", "probes:\n  - path: a\n    streams:\n      - kind: video\n        color: {}\n        image: {}\n    events: 0\n    replaced: 0001-01-01T00:00:00Z\n",
	"appearances:\n  - path: a\n    threshold: 0.36300001\n    margin: 1\n", "dialogue:\n  - path: a\n    themes: {war: {lines: 1}, love10: ~, love9: {tenths: 2}}\n", "trailerfile:\n", "trailerfile: {}\n",
	"items:\n\t- path: a\n", "items:\n  - path: a\n   reason: b\n", "items: [\n", "items:\n  - path: 'a\n", "a: b: c\n", "items:\n  - path: !!str 12\n", "items:\n  - path: !!binary YWJj\n", "items:\n  - path: !!binary \"***\"\n", "credits:\n  - {name: a, order: !!int \"5\"}\n", "credits:\n  - {name: a, order: !!float 5}\n", "credits:\n  - {name: a, order: !!int x}\n", "items:\n  - path: !mine a\n",
	"items:\n  - path: a\n...\nmore: text\n", "items:\n  - path: a\n---\nitems:\n  - path: b\n", "\"items\":\n  - \"path\": a\n", "{\"items\": [{\"path\": \"a\", \"id\": {\"tmdb\": 5}}]}\n", "%YAML 1.1\n---\nitems:\n  - path: a\n", "items:\r\n  - path: a\r\n    reason: b\r\n", "\ufeffitems:\n  - path: a\n",
}

var editedContributors = []string{"", "name: Jo Doe\n", "name: Jo Doe\nids: {imdb: nm1, tmdb: 31}\nborn: 1899-08-13\ndied: \"1980-04-29\"\ndiedFound: 2026-05-01\n", "mergedInto: .contributors/jo/jo-doe\n", "born: 1899\n", "name: Jo\nnote: mine\n", "name: [a]\n"}

var editedBillings = []string{"", "billing:\n  - name: Jo Doe\n    department: Acting\n    job: Actor\n  - name: \"12\"\n", "billing: []\n"}

func recordedCases(t *testing.T) []yamlCase {
	var cases []yamlCase
	add := func(name, file, in string) {
		out, err := answerYAML(file, in)
		cases = append(cases, yamlCase{Name: name, File: file, In: in, Out: out, Refused: err != nil})
	}
	var full likenLedger
	count := 0
	fill(reflect.ValueOf(&full).Elem(), &count)
	add("every field of a ledger", "ledger", written(t, full))
	var contributor contributorFile
	fill(reflect.ValueOf(&contributor).Elem(), &count)
	add("every field of a contributor", "contributor", written(t, contributor))
	for _, text := range recordedTexts {
		add(fmt.Sprintf("the text %q", text), "ledger", written(t, textEverywhere(text)))
		add(fmt.Sprintf("the title %q", text), "ledger", written(t, likenLedger{AlternateTitles: []alternateTitle{{Title: text}}}))
		// The Rust crate writes such a text in quotes everywhere, because this
		// program can read its own form only in a field of the whole file.
		if !strings.HasPrefix(text, " ") || !strings.Contains(text, "\n") {
			add(fmt.Sprintf("the name %q", text), "contributor", written(t, contributorFile{Name: text}))
		}
	}
	for _, number := range recordedNumbers {
		add(fmt.Sprint("the number ", number), "ledger", written(t, likenLedger{Probes: []probedFile{{Duration: number}},
			Appearances: []appearancesEntry{{Threshold: float32(number)}}}))
	}
	for _, at := range recordedTimes {
		add(at, "ledger", "files:\n  - path: a\n    "+at+"\n")
	}
	for at, in := range editedLedgers {
		add(fmt.Sprint("the edited ledger ", at), "ledger", in)
	}
	for at, in := range editedContributors {
		add(fmt.Sprint("the edited contributor ", at), "contributor", in)
	}
	for at, in := range editedBillings {
		add(fmt.Sprint("the edited billing ", at), "billing", in)
	}
	return cases
}

func TestTheRecordedYAMLIsWhatThisProgramAnswers(t *testing.T) {
	var made bytes.Buffer
	encoder := json.NewEncoder(&made)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", " ")
	if err := encoder.Encode(recordedCases(t)); err != nil {
		t.Fatal(err)
	}
	if *writeVolume {
		if err := os.WriteFile(recordedYAML, made.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	recorded, err := os.ReadFile(recordedYAML)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(recorded, made.Bytes()) {
		t.Errorf("%s has other answers than this program: run go test . -run TestTheRecordedYAML -write-volume", recordedYAML)
	}
}
