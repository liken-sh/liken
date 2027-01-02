package main

// The operator's own log: the helpers that keep the content of a library out of
// a line, and the writer that every line for a person goes through. A line
// names a title, a folder, or a person only by an opaque id, and keeps its
// counts and the cause of an error.

import (
	"bytes"
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
)

// A work is named by its provider ids in provider order, with a folder key
// hashed, and an episode by its numbers after them.
func TestAWorkIsNamedByItsProviderIDs(t *testing.T) {
	cases := []struct {
		name            string
		aliases         map[string]string
		season, episode int
		want            string
	}{
		{"a movie", map[string]string{"tmdb": "1001", "imdb": "tt0001"}, 0, 0, "imdb:tt0001 tmdb:1001"},
		{"an episode", map[string]string{"tvdb": "2002"}, 2, 5, "tvdb:2002 s02e05"},
		{"a folder key", map[string]string{"path": "some-film-1999"}, 0, 0, "path:" + hashed("some-film-1999")},
		{"no ids", nil, 0, 0, "a work with no ids"},
	}
	for _, c := range cases {
		if got := workNamed(c.aliases, c.season, c.episode); got != c.want {
			t.Errorf("%s: workNamed = %q, want %q", c.name, got, c.want)
		}
	}
}

// Lines from the pass, the bus reader, and the webhook server arrive at one
// writer at once, and each one lands whole on a line of its own.
func TestLinesFromManyGoroutinesLandWhole(t *testing.T) {
	operator, logged := loggingOperator(t, newFakeCluster())
	var group sync.WaitGroup
	for range 20 {
		group.Go(func() { operator.logf("one line of %d words", 5) })
	}
	group.Wait()

	lines := strings.Split(strings.TrimSuffix(logged.String(), "\n"), "\n")
	if len(lines) != 20 {
		t.Fatalf("lines = %d, want 20", len(lines))
	}
	for _, line := range lines {
		if line != "library.liken.sh: one line of 5 words" {
			t.Errorf("line = %q", line)
		}
	}
}

// An operator built with no log writes nothing and does not fail.
func TestAnOperatorWithNoLogWritesNothing(t *testing.T) {
	operator := testOperator(t, newFakeCluster())
	operator.log = nil
	operator.logf("a line nobody reads")
}

// The operator of testOperator with its log in a buffer the test reads.
func loggingOperator(t *testing.T, cluster *fakeCluster) (*operator, *bytes.Buffer) {
	t.Helper()
	operator := testOperator(t, cluster)
	logged := &bytes.Buffer{}
	operator.log = logged
	return operator, logged
}

// The lines of a log that hold every one of these words, so a test counts a
// line by its facts and not by its whole wording.
func linesWith(logged *bytes.Buffer, words ...string) []string {
	var found []string
	for line := range strings.SplitSeq(logged.String(), "\n") {
		held := line != ""
		for _, word := range words {
			held = held && strings.Contains(line, word)
		}
		if held {
			found = append(found, line)
		}
	}
	return found
}

// The test's own count of one line: exactly one line holds the words.
func wantOneLine(t *testing.T, logged *bytes.Buffer, words ...string) {
	t.Helper()
	if found := linesWith(logged, words...); len(found) != 1 {
		t.Errorf("lines with %q = %q, want one in:\n%s", words, found, logged.String())
	}
}

func TestACountCarriesItsNoun(t *testing.T) {
	cases := []struct {
		count int
		want  string
	}{{0, "0 folders"}, {1, "1 folder"}, {2, "2 folders"}}
	for _, c := range cases {
		if got := counted(c.count, "folder"); got != c.want {
			t.Errorf("counted(%d) = %q, want %q", c.count, got, c.want)
		}
	}
}

// An error names the path it failed on and the address it asked, and either
// one can carry a title, so the text keeps its cause and each path under a
// root and each web address turns into its opaque form. The root itself
// names no title and stays.
func TestAnErrorKeepsItsCauseAndLosesItsPaths(t *testing.T) {
	root := "/srv/movies"
	cases := []struct {
		name, text, want string
	}{
		{"an os error",
			"open /srv/movies/Some Film (2001)/movie.nfo: permission denied",
			"open path:" + hashed("Some Film (2001)/movie.nfo") + ": permission denied"},
		{"a wrapped error",
			"reading /srv/movies/Some Film (2001)/credits.yaml: open /srv/movies/Some Film (2001)/credits.yaml: no such file or directory",
			"reading path:" + hashed("Some Film (2001)/credits.yaml") +
				": open path:" + hashed("Some Film (2001)/credits.yaml") + ": no such file or directory"},
		{"a quoted path",
			`ffmpeg exited: '/srv/movies/Some Film (2001)/a.mkv' holds no stream`,
			`ffmpeg exited: 'path:` + hashed("Some Film (2001)/a.mkv") + `' holds no stream`},
		{"two failures in one run",
			"the art: open /srv/movies/A Film/x.jpg: denied; the probe: open /srv/movies/B Film/y.mkv: denied",
			"the art: open path:" + hashed("A Film/x.jpg") + ": denied; the probe: open path:" +
				hashed("B Film/y.mkv") + ": denied"},
		{"a path under the library claim",
			"open /library/Some Film/x.nfo: no such file or directory",
			"open path:" + hashed("Some Film/x.nfo") + ": no such file or directory"},
		{"a quote inside a title",
			"open /srv/movies/Someone's Film/x.nfo: denied",
			"open path:" + hashed("Someone's Film/x.nfo") + ": denied"},
		{"a path under the art claim",
			"open /art/Some Story/poster.jpg: no space left on device",
			"open path:" + hashed("Some Story/poster.jpg") + ": no space left on device"},
		{"a request",
			`Get "https://api.example.org/3/search/movie?query=Some+Film": dial tcp: i/o timeout`,
			`Get "https://api.example.org/` + hashed("3/search/movie?query=Some+Film") + `": dial tcp: i/o timeout`},
		{"an address at the end of a sentence",
			"fanart answered more than 10 bytes for https://assets.example.org/some-film-poster.jpg: stop",
			"fanart answered more than 10 bytes for https://assets.example.org/" +
				hashed("some-film-poster.jpg") + ": stop"},
		{"the root alone", "walking /srv/movies: done", "walking /srv/movies: done"},
		{"a neighbour of the root", "open /srv/moviesx/a: denied", "open /srv/moviesx/a: denied"},
		{"no path", "tmdb /search/movie: 429: slow down", "tmdb /search/movie: 429: slow down"},
	}
	for _, c := range cases {
		if got := opaqueText(c.text, root); got != c.want {
			t.Errorf("%s: opaqueText =\n%q\nwant\n%q", c.name, got, c.want)
		}
	}
}

// A path the log names on its own reads the same as the same path inside an
// error, so a person matches the two lines by the hash.
func TestAPathReadsAsTheHashOfItsPlaceUnderTheRoot(t *testing.T) {
	cases := []struct {
		path, want string
	}{
		{"/srv/media/Some Film (2001)", "path:" + hashed("Some Film (2001)")},
		{"Some Film (2001)", "path:" + hashed("Some Film (2001)")},
	}
	for _, c := range cases {
		if got := opaquePath("/srv/media", c.path); got != c.want {
			t.Errorf("opaquePath(%q) = %q, want %q", c.path, got, c.want)
		}
	}
}

// wantOpaque checks one log against the rule: every word in want is in it,
// and no word in hidden is.
func wantOpaque(t *testing.T, logged string, want, hidden []string) {
	t.Helper()
	for _, word := range want {
		if !strings.Contains(logged, word) {
			t.Errorf("log = %q, want %q", logged, word)
		}
	}
	for _, word := range hidden {
		if strings.Contains(logged, word) {
			t.Errorf("log = %q, want no %q", logged, word)
		}
	}
}

// A worker's failure reaches the operator's line word for word, with a path
// in it made opaque, so an older worker's text keeps no title either.
func TestTheOperatorRepeatsAFailureWithItsPathsOpaque(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		operator, logged := loggingOperator(t, newFakeCluster())
		failed := runFailed
		failed.Failure = "the art: open /library/Some Film (2001)/poster.jpg: permission denied"

		publishRuns(operator, runStarted)
		publishRuns(operator, runStarted, failed)

		wantOpaque(t, logged.String(),
			[]string{"with a failure: the art: open " + opaquePath(libraryMountPath, "Some Film (2001)/poster.jpg") +
				": permission denied"},
			[]string{"Some Film"})
	})
}

// A Play's API error names the Play in its request, and the line carries the
// hash of that name.
func TestAPlayErrorCarriesTheHashOfTheName(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		err := errors.New("PATCH /apis/media.liken.sh/v1alpha1/namespaces/house/plays/den-some-film: " +
			"500 Internal Server Error: the API server is unwell")

		got := playError(err, "den-some-film")

		want := "PATCH /apis/media.liken.sh/v1alpha1/namespaces/house/plays/" + hashed("den-some-film") +
			": 500 Internal Server Error: the API server is unwell"
		if got != want {
			t.Errorf("error = %q, want %q", got, want)
		}
	})
}
