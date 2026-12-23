package main

// dialoguethemes_test.go proves that the words of a video reach the score of
// its themes: the fact counts them once, its ledger holds the count, and the
// walk scores with it.

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/library-operator/subtitletracks"
	"github.com/liken-sh/liken/library-operator/subtitletracks/subtitletrackstest"
)

const themeOfWords = `|christmas|movies|4|[["dialogue",4,"20 lines in 10 tenths"]]`

// A film that says Christmas in 20 lines from its start to its end, and that
// nothing else of the film mentions.
func christmasTrack() subtitletrackstest.Track {
	track := subtitletrackstest.Track{Codec: "S_TEXT/UTF8", Language: "eng"}
	for at := range 20 {
		track.Lines = append(track.Lines, subtitletrackstest.Line{Start: (at + 1) * 60_000, End: (at+1)*60_000 + 900,
			Text: "The boats stay in for Christmas."})
	}
	return track
}

func (f dialogueFilm) themes(t *testing.T) string {
	t.Helper()
	line := themeLines(t, f.catalog, f.work.library)
	if at := strings.Index(line, "|"); at >= 0 {
		return line[at:]
	}
	return line
}

func TestTheWordsAloneGiveAFilmItsTheme(t *testing.T) {
	track := christmasTrack()
	var cues []subtitletracks.Cue
	for _, line := range track.Lines {
		cues = append(cues, subtitletracks.Cue{Start: int64(line.Start), End: int64(line.End), Text: line.Text})
	}
	tests := []struct {
		name    string
		track   subtitletrackstest.Track
		sidecar string
	}{
		{name: "from a track in the video", track: track},
		{name: "from a file beside the video", track: englishTrack("The tide is out."), sidecar: string(subtitletracks.SubRip(cues))},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			film := newDialogueFilm(t, test.track)
			if test.sidecar != "" {
				writeFile(t, filepath.Join(film.root, dialogueSidecar), test.sidecar)
				film.walk(t, dialogueTitle)
			}
			if got := film.themes(t); got != "" {
				t.Fatalf("themes = %q before the read, want none", got)
			}

			film.run(t)

			if got := film.themes(t); got != themeOfWords {
				t.Errorf("themes = %q, want %q", got, themeOfWords)
			}
			film.walk(t, dialogueTitle)
			if got := film.themes(t); got != themeOfWords {
				t.Errorf("themes after a walk = %q, want %q", got, themeOfWords)
			}
		})
	}
}

// A walk that began before the read has seen no words in the film. Its sweep
// comes after, and must leave the theme.
func TestAWalkThatBeganBeforeTheReadKeepsTheTheme(t *testing.T) {
	film := newDialogueFilm(t, christmasTrack())
	if err := film.catalog.ensureSeen(t.Context()); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	seen := walkMovies(film.root, film.work.library, nil)
	film.run(t)

	if err := flushWalk(t.Context(), film.catalog, seen, began.UnixNano()); err != nil {
		t.Fatal(err)
	}
	if _, err := pruneLibrary(t.Context(), film.catalog, film.work.library, began.UnixNano()); err != nil {
		t.Fatal(err)
	}

	if got := film.themes(t); got != themeOfWords {
		t.Errorf("themes = %q, want %q", got, themeOfWords)
	}
}

// A new vocabulary counts the words again from the small file, and never from
// the video. A count that a newer operator made stands, or two clusters on one
// volume would each count again after the other.
func TestANewVocabularyCountsTheWordsAgain(t *testing.T) {
	tests := []struct {
		name    string
		counted int
		open    bool
	}{
		{name: "an earlier vocabulary", counted: themeVocabularyVersion - 1, open: true},
		{name: "a later vocabulary", counted: themeVocabularyVersion + 1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			film := newDialogueFilm(t, christmasTrack())
			// The video has no French, and only a read of it could say so again.
			film.work.dialogueLanguages = []string{"en", "fr"}
			film.run(t)
			film.rest(t)
			ledger := film.ledger(t)
			ledger.Dialogue[0].Evidence = dialogueEvidence{Vocabulary: test.counted}
			writeFactLedger(t, filepath.Join(film.root, dialogueTitle), factDialogue, ledger)
			film.walk(t, dialogueTitle)
			film.opensNoVideo(t)
			if got := film.gap(t); (got != nil) != test.open {
				t.Fatalf("gap = %v, want open = %v", got, test.open)
			}

			film.run(t)

			if got := film.ledger(t).Dialogue[0].Evidence; (got.Vocabulary == themeVocabularyVersion) != test.open {
				t.Errorf("evidence = %+v, want a new count = %v", got, test.open)
			}
			if got := film.ledger(t).Attempts[0].Result; got != attemptFound {
				t.Errorf("attempt = %q, want %q with no read of the video", got, attemptFound)
			}
		})
	}
}

// An episode has words of its own, and the series takes no theme from them.
func TestTheWordsOfAnEpisodeGiveTheEpisodeItsTheme(t *testing.T) {
	const season = "Gold Camp (1994)/Season 1"
	root := t.TempDir()
	catalog, _ := newSQLiteCatalog(t)
	work, _ := testEnricher(t, libraryKindSeries, root, catalog)
	writeFile(t, filepath.Join(root, "Gold Camp (1994)", "tvshow.nfo"),
		`<tvshow><title>Gold Camp</title><uniqueid type="tvdb">5</uniqueid></tvshow>`)
	video := filepath.Join(root, season, "Gold Camp S01E10.mkv")
	data := string(subtitletrackstest.Matroska{Tracks: []subtitletrackstest.Track{christmasTrack()}}.Bytes())
	writeFile(t, video, data)
	writeFactLedger(t, filepath.Dir(video), factProbe, likenLedger{Probes: []probedFile{{
		Path: filepath.Base(video), At: ledgerTime, Modified: modifiedOf(t, video), Size: int64(len(data)), Counted: true,
		ActiveAreaMeasurement: activeAreaMeasurement,
		Streams:               []probedStream{{Kind: fileTypeVideo, Codec: "h264"}, {Kind: fileTypeSubtitle, Codec: "subrip"}}}}})
	if _, _, _, err := rescanFolder(t.Context(), catalog, work.folderScan(), filepath.Join(root, "Gold Camp (1994)")); err != nil {
		t.Fatal(err)
	}

	if err := work.dialogueFact(t.Context()); err != nil {
		t.Fatal(err)
	}

	want := `|christmas|episodes|4|[["dialogue",4,"20 lines in 10 tenths"]]`
	if got := themeLines(t, catalog, work.library); !strings.HasPrefix(got, "episode:") || !strings.HasSuffix(got, want) || strings.Contains(got, "\n") {
		t.Errorf("themes = %q, want one row for the episode with %q", got, want)
	}
}
