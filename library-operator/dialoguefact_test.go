package main

// dialoguefact_test.go proves the dialogue fact end to end on a small film:
// the walk that opens its gap, the text file and the ledger it writes, the
// rows that follow, and each change of the volume that opens the gap again.

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/library-operator/subtitletracks/subtitletrackstest"
)

const (
	dialogueTitle   = "Quiet Harbor (1974)"
	dialogueVideo   = dialogueTitle + "/Quiet Harbor (1974).mkv"
	dialogueText    = dialogueTitle + "/.liken/dialogue/Quiet Harbor (1974).mkv.en.srt"
	dialogueSidecar = dialogueTitle + "/Quiet Harbor (1974).en.srt"
	oneLineOfText   = "1\n00:00:01,000 --> 00:00:02,000\nThe tide is out.\n\n"
)

// dialogueFilm is one film on a volume, its catalog, and the fact's own
// container.
type dialogueFilm struct {
	root    string
	catalog *Catalog
	agent   *sqliteAgent
	work    *enricher
}

func englishTrack(lines ...string) subtitletrackstest.Track {
	track := subtitletrackstest.Track{Codec: "S_TEXT/UTF8", Language: "eng"}
	for at, line := range lines {
		track.Lines = append(track.Lines, subtitletrackstest.Line{Start: (at + 1) * 1000, End: (at + 2) * 1000, Text: line})
	}
	return track
}

func newDialogueFilm(t *testing.T, tracks ...subtitletrackstest.Track) dialogueFilm {
	t.Helper()
	film := dialogueFilm{root: t.TempDir()}
	film.catalog, film.agent = newSQLiteCatalog(t)
	film.work, _ = testEnricher(t, libraryKindMovies, film.root, film.catalog)
	film.add(t, dialogueTitle, tracks...)
	film.walk(t, dialogueTitle)
	return film
}

// add writes a film's video and the probe's record of it.
func (f dialogueFilm) add(t *testing.T, title string, tracks ...subtitletrackstest.Track) {
	t.Helper()
	path := filepath.Join(f.root, title, title+".mkv")
	data := string(subtitletrackstest.Matroska{Tracks: tracks}.Bytes())
	writeFile(t, path, data)
	streams := []probedStream{{Kind: fileTypeVideo, Codec: "h264"}}
	for range tracks {
		streams = append(streams, probedStream{Kind: fileTypeSubtitle, Codec: "subrip"})
	}
	writeFactLedger(t, filepath.Dir(path), factProbe, likenLedger{Probes: []probedFile{{
		Path: title + ".mkv", At: ledgerTime, Modified: modifiedOf(t, path), Size: int64(len(data)), Counted: true,
		ActiveAreaMeasurement: activeAreaMeasurement, Streams: streams}}})
}

func (f dialogueFilm) walk(t *testing.T, title string) {
	t.Helper()
	if _, _, _, err := rescanFolder(t.Context(), f.catalog, f.work.folderScan(), filepath.Join(f.root, title)); err != nil {
		t.Fatal(err)
	}
}

func (f dialogueFilm) run(t *testing.T) {
	t.Helper()
	if err := f.work.dialogueFact(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func (f dialogueFilm) gap(t *testing.T) []string {
	t.Helper()
	paths, err := f.work.gaps(t.Context(), factDialogue, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return paths
}

// texts is each row of the table as its language, source, and file.
func (f dialogueFilm) texts(t *testing.T) []string {
	t.Helper()
	var texts []string
	for _, row := range dialogueRowsOf(t, f.agent) {
		texts = append(texts, row.Language+" "+row.Source+" "+row.Text)
	}
	return texts
}

func (f dialogueFilm) ledger(t *testing.T) likenLedger {
	t.Helper()
	ledger, err := readLikenLedger(filepath.Join(f.root, dialogueTitle), factDialogue)
	if err != nil {
		t.Fatal(err)
	}
	return ledger
}

func TestATrackBecomesATextFileAndARow(t *testing.T) {
	film := newDialogueFilm(t, englishTrack("The tide is out.", "Then we walk."))

	film.run(t)

	want := "1\n00:00:01,000 --> 00:00:02,000\nThe tide is out.\n\n2\n00:00:02,000 --> 00:00:03,000\nThen we walk.\n\n"
	if got := readFileString(t, filepath.Join(film.root, dialogueText)); got != want {
		t.Errorf("text = %q, want %q", got, want)
	}
	wantRow := dialogueRow{Library: arrivalLibrary, Path: dialogueVideo, Language: "en", Text: dialogueText,
		Source: dialogueFromTrack, Modified: modifiedOf(t, filepath.Join(film.root, dialogueText))}
	if got := dialogueRowsOf(t, film.agent); !slices.Equal(got, []dialogueRow{wantRow}) {
		t.Errorf("rows = %+v, want %+v", got, wantRow)
	}
	if got := attemptResultOf(t, film.agent, factDialogue, dialogueVideo); got != attemptFound {
		t.Errorf("attempt = %q, want %q", got, attemptFound)
	}
	if got := film.gap(t); got != nil {
		t.Errorf("gap = %v, want none after the read", got)
	}
	if entry := film.ledger(t).Dialogue[0]; entry.Lines != 2 {
		t.Errorf("the ledger counts %d lines, want 2", entry.Lines)
	}
}

// The files are the truth, so a catalog that was lost gets the same rows from
// the next walk, and the fact has nothing to read again.
func TestAWalkOfALostCatalogWritesTheSameRows(t *testing.T) {
	film := newDialogueFilm(t, englishTrack("The tide is out."))
	film.run(t)
	before := dialogueRowsOf(t, film.agent)
	film.catalog, film.agent = newSQLiteCatalog(t)
	film.work.catalog = film.catalog

	film.walk(t, dialogueTitle)

	if got := dialogueRowsOf(t, film.agent); !slices.Equal(got, before) {
		t.Errorf("rows = %+v, want %+v", got, before)
	}
	if got := film.gap(t); got != nil {
		t.Errorf("gap = %v, want none", got)
	}
}

func TestASubtitleFileBesideAVideoIsItsText(t *testing.T) {
	film := newDialogueFilm(t, englishTrack("From the track."))
	writeFile(t, filepath.Join(film.root, dialogueSidecar), oneLineOfText)
	film.walk(t, dialogueTitle)

	film.run(t)

	if got, want := film.texts(t), []string{"en sidecar " + dialogueSidecar}; !slices.Equal(got, want) {
		t.Errorf("rows = %v, want %v", got, want)
	}
	if exists(filepath.Join(film.root, dialogueText)) {
		t.Error("the fact extracted a track of a language that has a subtitle file")
	}
	if got := film.gap(t); got != nil {
		t.Errorf("gap = %v, want none after the read", got)
	}
}

// Each change of the volume after the first read opens the gap, and the next
// read leaves the rows and the extracted files that are true of the volume.
func TestAChangeOfTheVolumeOpensTheGap(t *testing.T) {
	tests := []struct {
		name   string
		change func(t *testing.T, film dialogueFilm)
		want   []string
		text   string
	}{
		{name: "the extracted file is gone", want: []string{"en track " + dialogueText}, text: "The tide is out.",
			change: func(t *testing.T, film dialogueFilm) {
				if err := os.Remove(filepath.Join(film.root, dialogueText)); err != nil {
					t.Fatal(err)
				}
			}},
		{name: "another encode took the path", want: []string{"en track " + dialogueText}, text: "Another cut of the film.",
			change: func(t *testing.T, film dialogueFilm) {
				path := filepath.Join(film.root, dialogueVideo)
				writeFile(t, path, string(subtitletrackstest.Matroska{
					Tracks: []subtitletrackstest.Track{englishTrack("Another cut of the film.")}}.Bytes()))
			}},
		{name: "another encode with no text took the path",
			change: func(t *testing.T, film dialogueFilm) {
				path := filepath.Join(film.root, dialogueVideo)
				writeFile(t, path, string(subtitletrackstest.Matroska{}.Bytes()))
			}},
		{name: "a subtitle file arrived", want: []string{"en sidecar " + dialogueSidecar},
			change: func(t *testing.T, film dialogueFilm) {
				writeFile(t, filepath.Join(film.root, dialogueSidecar), oneLineOfText)
			}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			film := newDialogueFilm(t, englishTrack("The tide is out."))
			film.run(t)
			ageTheAttempts(t, filepath.Join(film.root, dialogueTitle), factDialogue)
			film.walk(t, dialogueTitle)
			test.change(t, film)
			film.walk(t, dialogueTitle)
			// A text of the earlier file or of no file is not the text of the video.
			if got := film.texts(t); test.name != "a subtitle file arrived" && got != nil {
				t.Errorf("rows = %v before the read, want none", got)
			}
			if got := film.gap(t); !slices.Equal(got, []string{dialogueVideo}) {
				t.Fatalf("gap = %v, want the film", got)
			}

			film.run(t)

			if got := film.texts(t); !slices.Equal(got, test.want) {
				t.Errorf("rows = %v, want %v", got, test.want)
			}
			held, _ := os.ReadFile(filepath.Join(film.root, dialogueText))
			if !strings.Contains(string(held), test.text) || (test.text == "") != (len(held) == 0) {
				t.Errorf("the extracted text is %q, want %q", held, test.text)
			}
			film.walk(t, dialogueTitle)
			if got := film.gap(t); got != nil {
				t.Errorf("gap = %v, want none after the second read", got)
			}
		})
	}
}

// ageTheAttempts moves a ledger's entries an hour back, so a file written now
// is a later one.
func ageTheAttempts(t *testing.T, folder, fact string) {
	t.Helper()
	ledger, err := readLikenLedger(folder, fact)
	if err != nil {
		t.Fatal(err)
	}
	for at := range ledger.Attempts {
		ledger.Attempts[at].At = ledger.Attempts[at].At.Add(-time.Hour)
	}
	for at := range ledger.Dialogue {
		ledger.Dialogue[at].At = ledger.Dialogue[at].At.Add(-time.Hour)
	}
	writeFactLedger(t, folder, fact, ledger)
}

// A video with nothing to read is a miss with its reason, so the fact does not
// open the file on every run.
func TestAVideoWithNoTextIsAMissWithAReason(t *testing.T) {
	unindexed := englishTrack("The tide is out.")
	unindexed.NoCues = true
	french := englishTrack("La mer est basse.")
	french.Language = "fre"
	commentary := englishTrack("We shot this at dawn.")
	commentary.Commentary = true
	empty := englishTrack(" ")
	tests := []struct {
		name   string
		track  subtitletrackstest.Track
		reason string
	}{
		{name: "the index does not locate the track", track: unindexed, reason: "index"},
		{name: "another language", track: french, reason: "no text track in en"},
		{name: "a commentary", track: commentary, reason: "no text track in en"},
		{name: "a track with no words", track: empty, reason: "no text"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			film := newDialogueFilm(t, test.track)

			film.run(t)

			attempt := film.ledger(t).Attempts[0]
			if attempt.Result != attemptNothing || !strings.Contains(attempt.Reason, test.reason) {
				t.Errorf("attempt = %s %q, want %s with %q", attempt.Result, attempt.Reason, attemptNothing, test.reason)
			}
			if got := film.gap(t); got != nil {
				t.Errorf("gap = %v, want none", got)
			}
		})
	}
}

func TestAVideoThatIsNoVideoIsAMiss(t *testing.T) {
	film := newDialogueFilm(t, englishTrack("The tide is out."))
	path := filepath.Join(film.root, dialogueVideo)
	writeFile(t, path, strings.Repeat("x", len(readFileString(t, path))))

	film.run(t)

	if got := attemptResultOf(t, film.agent, factDialogue, dialogueVideo); got != attemptNothing {
		t.Errorf("attempt = %q, want %q", got, attemptNothing)
	}
}

func TestAVideoThatWillNotOpenIsAnError(t *testing.T) {
	film := newDialogueFilm(t, englishTrack("The tide is out."))
	if err := os.Remove(filepath.Join(film.root, dialogueVideo)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(film.root, dialogueVideo), volumeDirectoryPerm); err != nil {
		t.Fatal(err)
	}

	film.run(t)

	if got := film.ledger(t).Attempts[0].Result; got != attemptError {
		t.Errorf("attempt = %q, want %q", got, attemptError)
	}
}

func TestTheLanguagesTheFactReads(t *testing.T) {
	spanish := englishTrack("La marea esta baja.")
	spanish.Language = "spa"
	unnamed := englishTrack("The tide is out.")
	unnamed.Language = "und"
	extracted := func(language, tag string) string {
		return language + " track " + dialogueTitle + "/.liken/dialogue/Quiet Harbor (1974).mkv." + tag + ".srt"
	}
	tests := []struct {
		name               string
		tracks             []subtitletrackstest.Track
		subtitles, library []string
		want               []string
	}{
		{name: "the household's subtitle languages", tracks: []subtitletrackstest.Track{englishTrack("Out."), spanish},
			subtitles: []string{"es", "en"}, library: []string{"fr"}, want: []string{extracted("en", "en"), extracted("es", "es")}},
		{name: "the library's languages where the household states none",
			tracks: []subtitletrackstest.Track{englishTrack("Out."), spanish}, library: []string{"es"},
			want: []string{extracted("es", "es")}},
		{name: "a track that names no language where no other has text", tracks: []subtitletrackstest.Track{unnamed},
			want: []string{extracted("", "und")}},
		{name: "no track without a name beside one with the language", want: []string{extracted("en", "en")},
			tracks: []subtitletrackstest.Track{unnamed, englishTrack("Out.")}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			film := newDialogueFilm(t, test.tracks...)
			film.work.dialogueLanguages = dialogueLanguages(test.subtitles, test.library)

			film.run(t)

			if got := film.texts(t); !slices.Equal(got, test.want) {
				t.Errorf("rows = %v, want %v", got, test.want)
			}
		})
	}
}

// A read of the ledger's own text file is enough to answer again, so a text
// that is still on the volume costs no second read of the video.
func TestATextOnTheVolumeIsNotExtractedAgain(t *testing.T) {
	film := newDialogueFilm(t, englishTrack("The tide is out."))
	film.run(t)
	corrected := strings.Replace(oneLineOfText, "out", "in", 1)
	writeFile(t, filepath.Join(film.root, dialogueText), corrected)
	setModified(t, filepath.Join(film.root, dialogueText), time.Now().Add(time.Minute))
	film.walk(t, dialogueTitle)

	film.run(t)

	if got := readFileString(t, filepath.Join(film.root, dialogueText)); got != corrected {
		t.Errorf("text = %q, want the file as a person left it", got)
	}
	if got := film.gap(t); got != nil {
		t.Errorf("gap = %v, want none", got)
	}
}

func TestARefreshExtractsTheTextAgain(t *testing.T) {
	film := newDialogueFilm(t, englishTrack("The tide is out."))
	film.run(t)
	writeFile(t, filepath.Join(film.root, dialogueText), strings.Replace(oneLineOfText, "out", "in", 1))
	ageTheAttempts(t, filepath.Join(film.root, dialogueTitle), factDialogue)
	film.walk(t, dialogueTitle)
	film.work.refresh = reopenTimes{Refresh: refreshTimes{factDialogue: time.Now().Add(-time.Minute)}}

	film.run(t)

	if got := readFileString(t, filepath.Join(film.root, dialogueText)); got != oneLineOfText {
		t.Errorf("text = %q, want the track of the video", got)
	}
}

// The newest arrival is first in the gap, so a new film never waits for the
// films a library already had.
func TestTheNewestArrivalIsFirstInTheGap(t *testing.T) {
	catalog, _ := newSQLiteCatalog(t)
	seed := &walkResult{}
	for path, arrived := range map[string]int64{"Old/a.mkv": 10, "New/b.mkv": 30, "Middle/c.mkv": 20} {
		seed.files = append(seed.files, fileRow{Library: arrivalLibrary, Path: path, Type: fileTypeVideo,
			Role: fileRolePrimary, Present: true, Arrived: arrived})
		seed.streams = append(seed.streams, streamRow{Library: arrivalLibrary, Path: path, Kind: fileTypeSubtitle, Codec: "ass"})
	}
	if err := upsertWalk(t.Context(), catalog, seed); err != nil {
		t.Fatal(err)
	}
	work, _ := testEnricher(t, libraryKindMovies, t.TempDir(), catalog)

	got, err := work.gaps(t.Context(), factDialogue, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"New/b.mkv", "Middle/c.mkv", "Old/a.mkv"}; !slices.Equal(got, want) {
		t.Errorf("gap = %v, want %v", got, want)
	}
}

// A first read of a library takes hours, so the phase has a time limit, and
// the operator schedules the next Job while the gap is open.
func TestTheDialoguePhaseHasATimeLimit(t *testing.T) {
	if !timeLimitedPhases[dialogueContainerName] {
		t.Error("the dialogue phase has no time limit")
	}
}

// The walk opens the gap for a new language, so every container that reads a
// folder has the languages, and none has them where the Library turns the fact
// off.
func TestTheContainersKnowTheLanguagesOfTheDialogue(t *testing.T) {
	off := false
	tests := []struct {
		name     string
		dialogue LibraryDialogue
		want     string
		runs     bool
	}{
		{name: "a library that states nothing", want: "en,es", runs: true},
		{name: "a library that turns it off", dialogue: LibraryDialogue{Enabled: &off}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			library := studioMovies()
			library.Spec.Dialogue = test.dialogue
			plan := libraryJob{mode: jobModeWalk, phases: servedPhases(library, providerSet{}), subtitleLanguages: []string{"en-US", "es"}}

			job := buildLibraryJob(library, providerSet{}, nil, plan, testJobImages, testJobBus, testNow)

			for _, container := range []string{scanPhase, factProbe} {
				if got := containerEnvironment(*jobContainer(job, container))[libraryDialogueLanguagesVariable]; got != test.want {
					t.Errorf("%s reads %s = %q, want %q", container, libraryDialogueLanguagesVariable, got, test.want)
				}
			}
			if got := slices.Contains(plan.included(), dialogueContainerName); got != test.runs {
				t.Errorf("the Job has the dialogue phase = %v, want %v", got, test.runs)
			}
			if got := libraryRunsFact(library, factDialogue); got != test.runs {
				t.Errorf("the metrics count the dialogue gap = %v, want %v", got, test.runs)
			}
		})
	}
}

func TestTheDialoguePhaseStartsNoVideoAfterItsTimeLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		film := newDialogueFilm(t, englishTrack("The tide is out."))
		film.work.stopStarting = time.Now()

		film.run(t)

		if got := film.ledger(t).Attempts; len(got) != 0 {
			t.Errorf("attempts = %+v, want none", got)
		}
	})
}

// A pod that stops in the middle of a film leaves the film in the gap for the
// next run, and not for the day an error holds.
func TestAStoppedReadRecordsNoAttempt(t *testing.T) {
	film := newDialogueFilm(t, englishTrack("The tide is out."))
	stopped, stop := context.WithCancel(t.Context())
	stop()

	_, _, err := film.work.readDialogue(stopped, dialogueVideo)

	if err == nil {
		t.Error("a stopped read answered no error")
	}
	if got := film.ledger(t).Attempts; len(got) != 0 {
		t.Errorf("attempts = %+v, want none", got)
	}
}

func TestTheLogNamesNoTitle(t *testing.T) {
	film := newDialogueFilm(t, englishTrack("The tide is out."))
	work, log := testEnricher(t, libraryKindMovies, film.root, film.catalog)

	if err := work.dialogueFact(t.Context()); err != nil {
		t.Fatal(err)
	}

	if want := "read the dialogue of 1 videos and found text for 1"; !strings.Contains(log.String(), want) {
		t.Errorf("log = %q, want %q", log, want)
	}
	if strings.Contains(log.String(), "Quiet") {
		t.Errorf("log = %q, want no title", log)
	}
}

// scanner is the walk of the whole library, over the film's catalog.
func (f dialogueFilm) scanner() *scanner {
	return &scanner{root: f.root, library: f.work.library, kind: libraryKindMovies, catalog: f.catalog,
		dialogueLanguages: f.work.dialogueLanguages}
}

func TestAFilmThatLeftTakesItsRows(t *testing.T) {
	tests := []struct {
		name string
		walk func(film dialogueFilm)
	}{
		{name: "in a walk of the library", walk: func(film dialogueFilm) {
			film.scanner().fullWalk(t.Context())
		}},
		{name: "in a walk of its folder", walk: func(film dialogueFilm) {
			film.scanner().rescan(t.Context(), filepath.Join(film.root, dialogueTitle))
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			film := newDialogueFilm(t, englishTrack("The tide is early."))
			film.add(t, "Slow Harbor (2003)", englishTrack("Nobody rows alone."))
			film.walk(t, "Slow Harbor (2003)")
			film.run(t)
			if held := film.texts(t); len(held) != 2 {
				t.Fatalf("rows = %v, want one for each film", held)
			}
			// A walk keeps the row of a file that is newer than its own start,
			// and the walk below starts in the second that wrote these.
			if _, err := film.agent.db.Exec(`UPDATE files SET modified = modified - 3600`); err != nil {
				t.Fatal(err)
			}
			if err := os.RemoveAll(filepath.Join(film.root, dialogueTitle)); err != nil {
				t.Fatal(err)
			}

			test.walk(film)

			want := []string{"en track Slow Harbor (2003)/.liken/dialogue/Slow Harbor (2003).mkv.en.srt"}
			if held := film.texts(t); !slices.Equal(held, want) {
				t.Errorf("rows = %v, want %v", held, want)
			}
		})
	}
}

// The rows of the walk say what to read. A subtitle file that a person deletes
// between the walk and the fact leaves the track of the video to read.
func TestASubtitleFileThatLeftAfterTheWalkGivesWayToTheTrack(t *testing.T) {
	film := newDialogueFilm(t, englishTrack("The tide is out."))
	beside := filepath.Join(film.root, dialogueTitle, dialogueTitle+".en.srt")
	writeFile(t, beside, oneLineOfText)
	film.walk(t, dialogueTitle)
	if err := os.Remove(beside); err != nil {
		t.Fatal(err)
	}

	film.run(t)

	if got, want := film.texts(t), []string{"en track " + dialogueText}; !slices.Equal(got, want) {
		t.Errorf("rows = %v, want %v", got, want)
	}
}

// Every video of a folder that takes no write would otherwise stay at the
// front of the gap, and each pass would read it again.
func TestAFolderThatTakesNoWriteLeavesTheGapForADay(t *testing.T) {
	film := newDialogueFilm(t, englishTrack("The tide is out."))
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only directory")
	}
	sealed := filepath.Join(film.root, dialogueTitle, likenDirectory)
	if err := os.Chmod(sealed, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(sealed, 0o755) })

	film.run(t)

	if got := attemptResultOf(t, film.agent, factDialogue, dialogueVideo); got != attemptError {
		t.Errorf("attempt = %q, want %q", got, attemptError)
	}
	if got := film.gap(t); got != nil {
		t.Errorf("gap = %v, want none until the attempt is a day old", got)
	}
}

// The answers of the video that was here before are not the new one's.
func TestANewVideoBesideASubtitleFileIsReadForTheOtherLanguages(t *testing.T) {
	film := newDialogueFilm(t, englishTrack("The tide is out."))
	film.work.dialogueLanguages = []string{"en", "es"}
	beside := filepath.Join(dialogueTitle, dialogueTitle+".en.srt")
	writeFile(t, filepath.Join(film.root, beside), oneLineOfText)
	film.walk(t, dialogueTitle)
	film.run(t)
	film.rest(t)
	writeFile(t, filepath.Join(film.root, dialogueVideo), string(subtitletrackstest.Matroska{Tracks: []subtitletrackstest.Track{
		englishTrack("Another cut of the film."), spanishTrack("Otra version.")}}.Bytes()))
	film.walk(t, dialogueTitle)

	film.run(t)

	if got, want := film.texts(t), []string{"en sidecar " + beside, "es track " + textIn("es")}; !slices.Equal(got, want) {
		t.Errorf("rows = %v, want %v", got, want)
	}
}

// A folder can arrive from anywhere with a ledger inside it, and a screen
// opens the path of a row. So a ledger names no file outside its directory.
func TestALedgerThatNamesAnotherFileGivesNoRow(t *testing.T) {
	for _, text := range []string{"notes.srt", "../Private (1999)/notes.srt", ".liken/dialogue/../../../Private (1999)/notes.srt", "/etc/notes.srt", ""} {
		t.Run(text, func(t *testing.T) {
			film := newDialogueFilm(t, englishTrack("The tide is out."))
			film.run(t)
			ageTheAttempts(t, filepath.Join(film.root, dialogueTitle), factDialogue)
			film.walk(t, dialogueTitle)
			secret := filepath.Join(film.root, "Private (1999)", "notes.srt")
			writeFile(t, secret, oneLineOfText)
			if err := os.Link(secret, filepath.Join(film.root, dialogueTitle, "notes.srt")); err != nil {
				t.Fatal(err)
			}
			ledger := film.ledger(t)
			ledger.Dialogue[0].Text = text
			ledger.Dialogue[0].Modified = modifiedOf(t, secret)
			ledger.Dialogue[0].At = time.Now()
			writeFactLedger(t, filepath.Join(film.root, dialogueTitle), factDialogue, ledger)

			film.walk(t, dialogueTitle)

			if got := film.texts(t); got != nil {
				t.Errorf("rows = %v, want none", got)
			}
			film.run(t)
			if got, want := film.texts(t), []string{"en track " + dialogueText}; !slices.Equal(got, want) {
				t.Errorf("rows after the fact = %v, want %v", got, want)
			}
			if !exists(secret) {
				t.Error("the fact removed a file outside its directory")
			}
		})
	}
}

// The rows of an episode come from a read of its whole series, so the seasons
// of one series share one read.
func TestTheSeasonsOfASeriesShareOneReadOfIt(t *testing.T) {
	const series = "Gold Camp (1994)"
	root := t.TempDir()
	catalog, _ := newSQLiteCatalog(t)
	work, _ := testEnricher(t, libraryKindSeries, root, catalog)
	nfo := filepath.Join(root, series, "tvshow.nfo")
	writeFile(t, nfo, `<tvshow><title>Gold Camp</title><uniqueid type="tvdb">5</uniqueid></tvshow>`)
	data := string(subtitletrackstest.Matroska{Tracks: []subtitletrackstest.Track{englishTrack("Gold.")}}.Bytes())
	for _, name := range []string{"Season 1/Gold Camp S01E01.mkv", "Season 2/Gold Camp S02E01.mkv", "Season 3/Gold Camp S03E01.mkv"} {
		video := filepath.Join(root, series, name)
		writeFile(t, video, data)
		writeFactLedger(t, filepath.Dir(video), factProbe, likenLedger{Probes: []probedFile{{
			Path: filepath.Base(video), At: ledgerTime, Modified: modifiedOf(t, video), Size: int64(len(data)), Counted: true,
			ActiveAreaMeasurement: activeAreaMeasurement,
			Streams:               []probedStream{{Kind: fileTypeVideo, Codec: "h264"}, {Kind: fileTypeSubtitle, Codec: "subrip"}}}}})
	}
	if _, _, _, err := rescanFolder(t.Context(), catalog, work.folderScan(), filepath.Join(root, series)); err != nil {
		t.Fatal(err)
	}
	opens := opensOf(t, nfo)
	readFolder(work.folderScan(), filepath.Join(root, series))
	one := opens()

	if err := work.dialogueFact(t.Context()); err != nil {
		t.Fatal(err)
	}

	if got := opens(); one == 0 || got != one {
		t.Errorf("the fact opened the file of the series %d times, want the %d of one read", got, one)
	}
	rows, err := catalog.queryStrings(t.Context(), `SELECT path FROM dialogue WHERE library = ?`, []any{work.library})
	if err != nil || len(rows) != 3 {
		t.Errorf("rows = %v, %v, want one for each season", rows, err)
	}
}

// opensOf counts the opens of a file from now on.
func opensOf(t *testing.T, path string) func() int {
	t.Helper()
	watch, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unix.Close(watch) })
	// Two equal events in a row are one in the queue, and an open and its
	// close are not equal.
	if _, err := unix.InotifyAddWatch(watch, path, unix.IN_OPEN|unix.IN_CLOSE_NOWRITE); err != nil {
		t.Fatal(err)
	}
	return func() int {
		events := make([]byte, 64<<10)
		read, err := unix.Read(watch, events)
		if err != nil {
			return 0
		}
		return read / unix.SizeofInotifyEvent / 2
	}
}
