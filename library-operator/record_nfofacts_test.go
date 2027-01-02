package main

// What this test proves: the answers in programs/testdata/nfofacts are those
// of this program. Each case is one fact of one item: the files before, what
// the providers answer, and the files after. RECORD=1 writes them.

import (
	"bytes"
	"context"
	"html"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

const (
	recordedFolder  = "Winter Harbour (2011)"
	recordedEpisode = "Season 01/Winter Harbour S01E02.mkv"
)

type recordedPerson struct {
	Name  string      `json:"name"`
	Role  string      `json:"role,omitempty"`
	Thumb string      `json:"thumb,omitempty"`
	IDs   providerIDs `json:"ids,omitempty"`
}

// One provider, and its answer: an error, a spent day, nothing, or values.
type recordedGiven struct {
	Block string `json:"block"`
	// error, spent, nothing, or empty for an answer.
	Ends          string           `json:"ends,omitempty"`
	Plot          string           `json:"plot,omitempty"`
	Tagline       string           `json:"tagline,omitempty"`
	Genres        []string         `json:"genres,omitempty"`
	Studios       []string         `json:"studios,omitempty"`
	Creators      []string         `json:"creators,omitempty"`
	Premiered     string           `json:"premiered,omitempty"`
	Runtime       int              `json:"runtime,omitempty"`
	Certification string           `json:"certification,omitempty"`
	Rating        *float64         `json:"rating,omitempty"`
	Votes         int              `json:"votes,omitempty"`
	Cast          []recordedPerson `json:"cast,omitempty"`
	Directors     []recordedPerson `json:"directors,omitempty"`
	Writers       []recordedPerson `json:"writers,omitempty"`
}

type recordedFill struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	Fact string `json:"fact"`
	// Whether the item is an episode, which only the datasets rate.
	Episode bool      `json:"episode,omitempty"`
	At      time.Time `json:"at"`
	// The files of the library by their path. A path that ends with a slash is a directory.
	Before map[string]string `json:"before"`
	Given  []recordedGiven   `json:"given"`
	// The .nfo file that another program writes while the providers answer.
	Meanwhile *string `json:"meanwhile,omitempty"`
	// The ids that the providers were asked with, and the blocks that were asked.
	Asked   []string          `json:"asked"`
	AskedOf providerIDs       `json:"askedOf,omitempty"`
	Result  string            `json:"result"`
	Changed bool              `json:"changed"`
	After   map[string]string `json:"after"`
	Log     []string          `json:"log"`
}

type recordingAnswerer struct {
	given recordedGiven
	asked func(block string, ids providerIDs)
}

func (r recordingAnswerer) providerBlock() string { return r.given.Block }
func (r recordingAnswerer) serves(string) bool    { return true }

func (r recordingAnswerer) answer(_ context.Context, _ string, title titleRef) (factAnswer, bool, error) {
	r.asked(r.given.Block, title.ids)
	switch r.given.Ends {
	case "error":
		return factAnswer{}, false, providerStatusError{provider: r.given.Block, path: "/x", status: 500, body: "down"}
	case "spent":
		return factAnswer{}, false, errDailyLimit
	case "nothing":
		return factAnswer{}, false, nil
	}
	answer := factAnswer{Plot: r.given.Plot, Tagline: r.given.Tagline, Genres: r.given.Genres, Studios: r.given.Studios,
		Creators: r.given.Creators, Premiered: r.given.Premiered, RuntimeMinutes: r.given.Runtime,
		Certification: r.given.Certification}
	if r.given.Rating != nil {
		answer.Rating = &titleRating{Value: *r.given.Rating, Votes: r.given.Votes}
	}
	for at, one := range r.given.Cast {
		answer.Cast = append(answer.Cast, creditedActor{Name: one.Name, Role: one.Role, Thumb: one.Thumb,
			Order: at, IDs: maps.Clone(one.IDs)})
	}
	for _, one := range r.given.Directors {
		answer.Directors = append(answer.Directors, creditedPerson{Name: one.Name, IDs: maps.Clone(one.IDs)})
	}
	for _, one := range r.given.Writers {
		answer.Writers = append(answer.Writers, creditedPerson{Name: one.Name, IDs: maps.Clone(one.IDs)})
	}
	return answer, true, nil
}

func putTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for path, text := range files {
		absolute := filepath.Join(root, path)
		if strings.HasSuffix(path, "/") {
			if err := os.MkdirAll(absolute, 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		writeFile(t, absolute, text)
	}
}

// The files of a library, and its directories that hold none.
func treeOf(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == root {
			return err
		}
		relative := relativePath(root, path)
		if !entry.IsDir() {
			files[relative] = readFileString(t, path)
			return nil
		}
		if held, err := os.ReadDir(path); err != nil || len(held) == 0 {
			files[relative+"/"] = ""
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func (r *recordedFill) nfoPath() string {
	if r.Episode {
		return strings.TrimSuffix(recordedEpisode, ".mkv") + ".nfo"
	}
	name := movieNFOName
	if r.Kind == libraryKindSeries {
		name = seriesNFOName
	}
	return recordedFolder + "/" + name
}

// run fills the fact in a fresh library, on a clock that stands still.
func (r *recordedFill) run(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	putTree(t, root, r.Before)
	r.Asked = []string{}
	synctest.Test(t, func(t *testing.T) {
		// A library with a ledger had an earlier run.
		for path := range r.Before {
			if strings.Contains(path, likenDirectory) {
				time.Sleep(time.Hour)
				break
			}
		}
		r.At = time.Now().UTC()
		work, _ := testEnricher(t, r.Kind, root, nil)
		log := &bytes.Buffer{}
		work.log = log
		// The time of the datasets is a day before the time of the run.
		done := make(chan struct{})
		close(done)
		work.datasets = &datasetReads{done: done, modified: time.Now().UTC().Add(-24 * time.Hour),
			targets: map[string]*imdbTarget{}, ratings: map[string]titleRating{}}
		if r.Episode {
			target := &imdbTarget{id: "episode:tvdb:800001:s01e02", title: "The Ice", path: recordedEpisode}
			if len(r.Given) > 0 {
				target.imdb = "tt9000011"
				if r.Given[0].Rating != nil {
					work.datasets.ratings[target.imdb] = titleRating{Value: *r.Given[0].Rating, Votes: r.Given[0].Votes}
				}
			}
			work.datasets.targets[target.id] = target
			r.Result, r.Changed = work.fillEpisodeRating(t.Context(), target.id)
		} else {
			line := lineOf()
			for _, given := range r.Given {
				line.answerers = append(line.answerers, recordingAnswerer{given: given, asked: func(block string, ids providerIDs) {
					r.Asked, r.AskedOf = append(r.Asked, block), ids
					if r.Meanwhile != nil {
						writeFile(t, filepath.Join(root, r.nfoPath()), *r.Meanwhile)
					}
				}})
			}
			item := identityItem{id: "movie:tmdb:4242", path: recordedFolder, title: "Winter & Harbour"}
			r.Result, r.Changed = work.fillNFOFact(t.Context(), r.Fact, line, item)
		}
		r.Log = strings.Split(strings.TrimSuffix(log.String(), "\n"), "\n")
	})
	r.After = treeOf(t, root)
}

func scored(block string, value float64, votes int) recordedGiven {
	return recordedGiven{Block: block, Rating: &value, Votes: votes}
}

// What the providers answer for each fact: a first time, and then something else.
func recordedAnswers(fact string) (first, second []recordedGiven) {
	imdb := providerIDs{"imdb": "nm9000001"}
	switch fact {
	case factOverview:
		return []recordedGiven{
			{Block: "tmdb", Plot: "A keeper watches the ice.\n\nTwice & <again>.", Genres: []string{"Drama", "Science Fiction"},
				Studios: []string{"Harbour Pictures", " "}, Premiered: "2011-05-06", Runtime: 101},
			{Block: "omdb", Plot: "Another plot.", Genres: []string{"Sci-Fi", " Mystery "}, Studios: []string{"Harbour Pictures", "Ice \"9\""}},
			{Block: "tvmaze", Creators: []string{"Ilse Marr"}},
		}, []recordedGiven{
			{Block: "omdb", Ends: "nothing"}, {Block: "tmdb", Genres: []string{"Drama"}, Runtime: 102}}
	case factTagline:
		return []recordedGiven{{Block: "tmdb", Tagline: "The ice & the <sea>."}},
			[]recordedGiven{{Block: "tmdb", Tagline: "Another line."}}
	case factCertification:
		return []recordedGiven{{Block: "omdb", Ends: "spent"}, {Block: "tmdb", Certification: "PG-13"}, {Block: "omdb", Certification: "R"}},
			[]recordedGiven{{Block: "tmdb", Certification: "NR"}}
	case factCredits:
		return []recordedGiven{
			{Block: "tmdb", Cast: []recordedPerson{{Name: "Nora Vance", Role: "Captain & Keeper", Thumb: "https://image.tmdb.org/t/p/original/a.jpg"},
				{Name: " Ada Ferris "}, {Name: "ADA FERRIS", Role: "Twice"}, {Name: " "}},
				Directors: []recordedPerson{{Name: "Ilse Marr"}}, Writers: []recordedPerson{{Name: "Tom Reeve"}, {Name: "tom reeve"}}},
			{Block: "imdb", Cast: []recordedPerson{{Name: "Paul Stone", IDs: imdb}}},
			{Block: "tvmaze", Cast: []recordedPerson{{Name: "Paul Stone", Role: "Pilot"}}},
		}, []recordedGiven{{Block: "tmdb"}}
	}
	return []recordedGiven{scored("tmdb", 8.4, 1234), scored("omdb", 1, 0)}, []recordedGiven{scored("imdb", 7, 0)}
}

const recordedMovie = `<?xml version="1.0" encoding="utf-8"?>
<movie>
  <title>Winter Harbour</title>
  <uniqueid type="tmdb" default="true">4242</uniqueid>
  <uniqueid type="imdb">tt9000001</uniqueid>
</movie>
`

// The .nfo files that other programs and people leave.
var recordedDocuments = []struct{ name, text string }{
	{"ids alone", recordedMovie},
	{"every group by another", `<?xml version="1.0" encoding="utf-8" standalone="yes"?>
<movie>
  <!-- <plot>not this one</plot> -->
  <plot>Mine.</plot>
  <tagline>My line.</tagline>
  <mpaa>US:PG</mpaa>
  <genre>Ice</genre>
  <ratings>
    <rating default="false" max="10" name="imdb">
      <value>7.00</value>
      <votes>1</votes>
    </rating>
    <rating name="ThemovieDB" max="10"><value>8.44</value></rating>
    <rating name="metacritic" max="100"><value>1</value></rating>
  </ratings>
  <actor><name>Nora Vance</name><role>Captain</role><order>1</order></actor>
  <actor><name>Ada Ferris</name><order>0</order></actor>
  <director>Ilse Marr</director>
  <credits>Tom Reeve</credits>
  <set><name>Harbours</name></set>
</movie>
`},
	{"empty elements", "<movie>\r\n\t<title>W</title>\r\n\t<plot/>\r\n\t<tagline />\r\n\t<mpaa></mpaa>\r\n\t<ratings />\r\n\t<actor/>\r\n</movie>\r\n"},
	{"a byte order mark", "\ufeff<movie><title>W</title><plot>x</plot><tmdbid>7</tmdbid></movie>"},
	{"a root of one tag", `<movie/>`},
	{"another root", "<video><plot>x</plot></video>\n"},
	{"empty", ""},
	{"a declaration alone", `<?xml version="1.0"?>` + "\n"},
	{"text", "https://www.themoviedb.org/movie/4242\n"},
	{"no end", "<movie>\n  <plot>x</plot>\n  <tagline>y</tagline>\n"},
	{"another encoding", `<?xml version="1.0" encoding="iso-8859-1"?><movie><plot>x</plot></movie>`},
	{"a loose ampersand", "<movie>\n  <title>Ice & Sea</title>\n  <tagline>Ice &nbsp; &foo; Sea</tagline>\n</movie>\n"},
	{"two taglines", "<movie>\n  <tagline></tagline>\n  <tagline> second </tagline>\n  <plot>a</plot>\n  <x/>\n  <plot>b</plot>\n</movie>\n"},
	{"a link after the end", recordedMovie + "https://www.themoviedb.org/movie/4242"},
}

func TestTheRecordedFillsAreCurrent(t *testing.T) {
	nfo := recordedFolder + "/" + movieNFOName
	with := func(tree map[string]string, path, text string) map[string]string {
		made := maps.Clone(tree)
		made[path] = text
		return made
	}
	without := func(tree map[string]string, path string) map[string]string {
		made := maps.Clone(tree)
		delete(made, path)
		if made[recordedFolder+"/"] = ""; len(made) > 1 {
			delete(made, recordedFolder+"/")
		}
		return made
	}
	var fills []recordedFill
	fill := func(name, fact string, before map[string]string, given []recordedGiven, meanwhile *string) recordedFill {
		one := recordedFill{Name: name, Kind: libraryKindMovies, Fact: fact, Before: before, Given: given, Meanwhile: meanwhile}
		one.run(t)
		fills = append(fills, one)
		return one
	}

	empty := map[string]string{recordedFolder + "/": ""}
	for _, fact := range nfoFacts {
		first, second := recordedAnswers(fact)
		fill("no file", fact, empty, first, nil)
		fill("a directory in its place", fact, map[string]string{nfo + "/": ""}, first, nil)
		for _, document := range recordedDocuments {
			fill(document.name, fact, map[string]string{nfo: document.text}, first, nil)
		}
		base := map[string]string{nfo: recordedMovie}
		ours := fill("our own", fact, base, first, nil)
		fill("our own, the same answer", fact, ours.After, first, nil)
		fill("our own, another answer", fact, ours.After, second, nil)
		fill("our own, no answer", fact, ours.After, []recordedGiven{{Block: "tmdb", Ends: "nothing"}}, nil)
		fill("our own, an empty answer", fact, ours.After, []recordedGiven{{Block: "tmdb"}}, nil)
		fill("our own, an error", fact, ours.After, []recordedGiven{{Block: "tmdb", Ends: "error"}}, nil)
		fill("our own, an error after an answer", fact, ours.After, append(append([]recordedGiven{}, second...), recordedGiven{Block: "tvmaze", Ends: "error"}), nil)
		fill("our own, a spent day", fact, ours.After, []recordedGiven{{Block: "omdb", Ends: "spent"}}, nil)
		fill("our own, a spent day and nothing", fact, ours.After, []recordedGiven{{Block: "omdb", Ends: "spent"}, {Block: "tmdb", Ends: "nothing"}}, nil)
		fill("our own, and nobody to ask", fact, ours.After, nil, nil)

		// A person changes one letter of the group, moves it, or adds to the file around it.
		written := ours.After[nfo]
		for _, edit := range []struct{ name, old, new string }{
			{"a letter of the group", "</", " </"},
			{"a letter outside", "<title>Winter", "<title>The Winter"},
			{"other line ends", "\n", "\r\n"},
			{"other indents", "\n  ", "\n\t"},
			{"a comment before the end", "</movie>", "  <!-- mine -->\n</movie>"},
		} {
			fill("our own, changed: "+edit.name, fact, with(ours.After, nfo, strings.ReplaceAll(written, edit.old, edit.new)), second, nil)
		}
		fill("our own, and the file is gone", fact, without(ours.After, nfo), second, nil)
		fill("our own, and the group is gone", fact, with(ours.After, nfo, recordedMovie), second, nil)
		fill("our own, and another group is there", fact, with(ours.After, nfo, recordedDocuments[1].text), second, nil)
		fill("our own, and the file is broken", fact, with(ours.After, nfo, strings.TrimSuffix(written, "</movie>\n")), second, nil)

		// Another program writes the file while the providers answer.
		for _, other := range []struct{ name, text string }{
			{"every group by another", recordedDocuments[1].text}, {"empty", ""}, {"broken", "<movie><plot>"},
			{"ids of another title", strings.ReplaceAll(recordedMovie, "4242", "4343")},
		} {
			fill("written meanwhile: "+other.name, fact, base, first, &other.text)
			fill("our own, written meanwhile: "+other.name, fact, ours.After, second, &other.text)
		}

		ledger := recordedFolder + "/.liken/" + likenLedgerName(fact)
		fill("a ledger that can't be read", fact, map[string]string{nfo: recordedMovie, ledger: "items: [\n"}, first, nil)
		fill("a directory for the ledger", fact, map[string]string{nfo: recordedMovie, ledger + "/": ""}, first, nil)
		fill("a file for the ledgers' folder", fact, map[string]string{nfo: recordedMovie, recordedFolder + "/.liken": "x"}, first, nil)
	}

	// An overview that was written with the tagline in its group.
	group := overviewGroupWithTagline()
	old := strings.Replace(recordedMovie, "</movie>", "  <plot>x</plot>\n  <tagline>y</tagline>\n</movie>", 1)
	hash, err := groupHash([]byte(old), group)
	if err != nil {
		t.Fatal(err)
	}
	earlier := map[string]string{nfo: old, recordedFolder + "/.liken/" + likenLedgerName(factOverview): "items:\n  - path: .\n    provider: tmdb\n    wrote: " + hash + "\n"}
	_, second := recordedAnswers(factOverview)
	fill("our own, with the tagline", factOverview, earlier, second, nil)
	fill("our own, with the tagline changed", factOverview, with(earlier, nfo, strings.Replace(old, ">y<", ">z<", 1)), second, nil)

	// An episode, whose ledger is the one of its season.
	nfo = strings.TrimSuffix(recordedEpisode, ".mkv") + ".nfo"
	episode := func(name string, before map[string]string, given []recordedGiven) recordedFill {
		one := recordedFill{Name: name, Kind: libraryKindSeries, Fact: factRatingIMDb, Episode: true, Before: before, Given: given}
		one.run(t)
		fills = append(fills, one)
		return one
	}
	first, second := []recordedGiven{scored("imdb", 8.3, 850)}, []recordedGiven{scored("imdb", 8.5, 900)}
	document := "<episodedetails>\n  <title>The Ice</title>\n  <season>1</season>\n  <episode>2</episode>\n</episodedetails>\n"
	episode("no file", map[string]string{recordedEpisode: ""}, first)
	episode("a file with nothing in it", map[string]string{nfo: ""}, first)
	episode("a directory in its place", map[string]string{nfo + "/": ""}, first)
	episode("no id", map[string]string{nfo: document}, nil)
	episode("no rating", map[string]string{nfo: document}, []recordedGiven{{Block: "imdb"}})
	episode("the same rating by another", map[string]string{nfo: strings.Replace(document, "</ep", "<ratings><rating name=\"imdb\"><value>8.3</value></rating></ratings></ep", 1)}, first)
	episode("two episodes", map[string]string{nfo: document + strings.ReplaceAll(document, ">2<", ">3<")}, first)
	ours := episode("its own", map[string]string{nfo: document}, first)
	episode("its own, the same answer", ours.After, first)
	episode("its own, another answer", ours.After, second)
	episode("its own, no rating", ours.After, []recordedGiven{{Block: "imdb"}})
	episode("its own, changed", with(ours.After, nfo, strings.Replace(ours.After[nfo], "850", "851", 1)), second)
	episode("its own, and the group is gone", with(ours.After, nfo, document), second)
	episode("its own, and the file is broken", with(ours.After, nfo, strings.Replace(ours.After[nfo], "</title>", "", 1)), second)
	other := maps.Clone(ours.After)
	other["Season 01/Winter Harbour S01E03.nfo"] = document
	for path, text := range ours.After {
		if strings.Contains(path, likenDirectory) {
			other[path] = strings.ReplaceAll(text, "S01E02", "S01E03")
		}
	}
	episode("the ledger of another episode", other, first)
	// Two files, because a file of the repository has at most 500 KB.
	var ratings, texts []recordedFill
	for _, fill := range fills {
		if strings.HasPrefix(fill.Fact, "rating.") {
			ratings = append(ratings, fill)
		} else {
			texts = append(texts, fill)
		}
	}
	keepRecorded(t, "nfofacts/ratings.json", ratings)
	keepRecorded(t, "nfofacts/texts.json", texts)
}

func TestTheRecordedMarkupIsCurrent(t *testing.T) {
	cases := []string{
		"", "One line.", "<p>The <b>last</b> boat.</p><p>It&#39;s late.</p>", "One<br>Two<br/>Three<br />Four<BR>Five",
		" <p> </p> \n<p>Left</p>\n\n<p>Right</p> ", "a < b and c > d", "a <b", "<<p>>", "<p\nclass='x'>Across</p>",
		"Salt &amp; Smoke", "Salt &amp Smoke", "Salt &ampere", "&lt;b&gt;", "&nbsp;Caf&eacute;&nbsp;", "&notit; &notin; &no",
		"&NotEqualTilde; &bne;", "&unknown; &unknown &", "&;", "&#;", "&#x;", "&#xZ", "&#5", "&#5;", "&#5 x", "&#65", "&#65x",
		"&#x41;&#X4a;", "&#x4a", "&#xa x", "&#0;", "&#xD800;", "&#x110000;", "&#128;&#150;&#x9f;", "&#8217;", "&amp;amp;",
		"&copy2027", "&CounterClockwiseContourIntegral;", "&hellip;&mdash;", "é&é;", "&Aacutex", "&a", "&#", "&#x", "&#xé;",
	}
	var answers [][2]string
	for _, markup := range cases {
		answers = append(answers, [2]string{markup, tvmazePlot(markup)})
	}
	keepRecorded(t, "nfofacts/markup.json", answers)
}

// The names in the Rust table are those that Go knows.
func TestTheNamesOfCharactersAreThoseOfGo(t *testing.T) {
	table, err := os.ReadFile("programs/src/facts/nfo/markup/names.rs")
	if err != nil {
		t.Fatal(err)
	}
	rows := regexp.MustCompile(`\(\s*"([^"]+)",\s*"([^"]+)",?\s*\)`).FindAllStringSubmatch(string(table), -1)
	if len(rows) != 2229 {
		t.Fatalf("the table has %d names", len(rows))
	}
	for _, row := range rows {
		var want strings.Builder
		for _, character := range regexp.MustCompile(`\\u\{([0-9A-F]+)\}`).FindAllStringSubmatch(row[2], -1) {
			number, err := strconv.ParseInt(character[1], 16, 32)
			if err != nil {
				t.Fatal(err)
			}
			want.WriteRune(rune(number))
		}
		if got := html.UnescapeString("&" + row[1]); got != want.String() {
			t.Errorf("%s is %q and not %q", row[1], got, want.String())
		}
	}
}
