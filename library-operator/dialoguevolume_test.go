package main

// dialoguevolume_test.go proves what the dialogue fact does with a volume that
// is not its own to change as it likes: one that refuses writes, one that
// another cluster writes to as well, one with symbolic links in it, and one
// that a film leaves while the fact works.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/library-operator/subtitletracks/subtitletrackstest"
)

const otherDialogueTitle = "Slow Harbor (2003)"

func spanishTrack(lines ...string) subtitletrackstest.Track {
	track := englishTrack(lines...)
	track.Language = "spa"
	return track
}

func textIn(tag string) string {
	return dialogueTitle + "/.liken/dialogue/Quiet Harbor (1974).mkv." + tag + ".srt"
}

// seal takes every write from a folder, as a read-only mount does.
func seal(t *testing.T, folder string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root writes to any folder")
	}
	if err := os.Chmod(folder, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(folder, volumeDirectoryPerm) })
}

// opensNoVideo makes the log name a video that the fact tries to open.
func (f dialogueFilm) opensNoVideo(t *testing.T) {
	t.Helper()
	path := filepath.Join(f.root, dialogueVideo)
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, volumeFilePerm) })
}

func TestAFolderThatRefusesWritesIsNotRead(t *testing.T) {
	film := newDialogueFilm(t, englishTrack("The tide is out."))
	log := &strings.Builder{}
	film.work.log = log
	film.opensNoVideo(t)
	seal(t, filepath.Join(film.root, dialogueTitle, likenDirectory))

	film.run(t)

	if strings.Contains(log.String(), "could not read the dialogue") {
		t.Errorf("the fact opened a video whose text it cannot keep: %s", log)
	}
	if got := attemptResultOf(t, film.agent, factDialogue, dialogueVideo); got != attemptError {
		t.Errorf("attempt = %q, want %q", got, attemptError)
	}
	if got := film.gap(t); got != nil {
		t.Errorf("gap = %v, want none until the next walk", got)
	}
}

// A read-only volume ends the pass, and any other refusal is about one folder.
func TestOnlyAReadOnlyVolumeEndsThePass(t *testing.T) {
	for _, test := range []struct {
		cause  error
		volume bool
	}{{cause: unix.EROFS, volume: true}, {cause: unix.EACCES}, {cause: unix.ENOSPC}} {
		err := refusedWrite(&fs.PathError{Op: "open", Path: "dialogue.yaml", Err: test.cause})

		if errors.Is(err, unix.EROFS) != test.volume || errors.Is(err, errDialogueRefused) == test.volume {
			t.Errorf("%v reads as %v, want the volume = %v", test.cause, err, test.volume)
		}
	}
}

// anotherCluster is a second operator over the same volume, with a catalog and
// a language of its own.
func (f dialogueFilm) anotherCluster(t *testing.T, languages ...string) dialogueFilm {
	t.Helper()
	other := dialogueFilm{root: f.root}
	other.catalog, other.agent = newSQLiteCatalog(t)
	other.work, _ = testEnricher(t, libraryKindMovies, f.root, other.catalog)
	other.work.dialogueLanguages = languages
	return other
}

func TestTwoClustersKeepTheTextOfEachOther(t *testing.T) {
	first := newDialogueFilm(t, englishTrack("The tide is out."), spanishTrack("La marea esta baja."))
	first.work.dialogueLanguages = []string{"en"}
	second := first.anotherCluster(t, "es")
	second.walk(t, dialogueTitle)
	first.run(t)
	second.run(t)
	both := []string{"en track " + textIn("en"), "es track " + textIn("es")}

	for range 2 {
		ageTheAttempts(t, filepath.Join(first.root, dialogueTitle), factDialogue)
		for _, cluster := range []dialogueFilm{first, second} {
			cluster.walk(t, dialogueTitle)
			if got := cluster.gap(t); got != nil {
				t.Errorf("gap = %v, want none for %v", got, cluster.work.dialogueLanguages)
			}
			if got := cluster.texts(t); !slices.Equal(got, both) {
				t.Errorf("rows = %v, want %v", got, both)
			}
		}
	}
}

// rest puts the fact's read an hour in the past, on the volume and in the
// catalog, so the next walk is a later one.
func (f dialogueFilm) rest(t *testing.T) {
	t.Helper()
	ageTheAttempts(t, filepath.Join(f.root, dialogueTitle), factDialogue)
	f.walk(t, dialogueTitle)
}

// A walk reads a folder, the fact then writes its texts, and the walk writes
// what it read and sweeps. The next walk is the first to see the texts.
func TestATextWrittenBesideAWalkStaysAfterItsSweep(t *testing.T) {
	for name, sweep := range map[string]func(ctx context.Context, catalog *Catalog, epoch int64) (int, error){
		"a walk": func(ctx context.Context, catalog *Catalog, epoch int64) (int, error) {
			return pruneLibrary(ctx, catalog, arrivalLibrary, epoch)
		},
		"a rescan": func(ctx context.Context, catalog *Catalog, epoch int64) (int, error) {
			return pruneScope(ctx, catalog, arrivalLibrary, dialogueTitle, epoch)
		},
	} {
		t.Run(name, func(t *testing.T) {
			film := newDialogueFilm(t, christmasTrack())
			read := walkMovies(film.root, arrivalLibrary, nil)
			epoch := time.Now().UnixNano()
			film.run(t)
			written := film.texts(t)
			if err := flushWalk(t.Context(), film.work.catalog, read, epoch); err != nil {
				t.Fatal(err)
			}

			if _, err := sweep(t.Context(), film.work.catalog, epoch); err != nil {
				t.Fatal(err)
			}

			if got := film.texts(t); len(got) == 0 || !slices.Equal(got, written) {
				t.Errorf("rows = %v, want the %v the fact wrote", got, written)
			}
			themes, err := film.work.catalog.queryStrings(t.Context(), `SELECT theme FROM themes WHERE library = ?`, []any{arrivalLibrary})
			if err != nil || !slices.Contains(themes, themeChristmas) {
				t.Errorf("themes = %v, %v, want the one the fact wrote", themes, err)
			}
		})
	}
}

// Both clusters can read one video at the same time, and the one that ends last
// has not seen the text of the other.
func TestATextWrittenDuringAReadStays(t *testing.T) {
	first := newDialogueFilm(t, englishTrack("The tide is out."), spanishTrack("La marea esta baja."))
	first.work.dialogueLanguages = []string{"en"}
	second := first.anotherCluster(t, "es")
	second.walk(t, dialogueTitle)
	video, err := first.work.dialogueVideoAt(dialogueVideo)
	if err != nil {
		t.Fatal(err)
	}
	answer := dialogueAnswer{asked: []string{"en"}}
	if err := first.work.extractTracks(t.Context(), video, answer.asked, &answer); err != nil {
		t.Fatal(err)
	}
	second.run(t)

	if _, err := first.work.finishDialogue(t.Context(), video, answer, nil); err != nil {
		t.Fatal(err)
	}

	var got []string
	for _, entry := range first.ledger(t).Dialogue {
		got = append(got, entry.Language)
	}
	slices.Sort(got)
	if want := []string{"en", "es"}; !slices.Equal(got, want) {
		t.Errorf("the ledger has %v, want %v", got, want)
	}
}

// The answer that one cluster has for a language ends with the file it is
// about, and with its text. Whichever cluster reads the video next, the other
// one still finds its own language missing.
func TestAClusterReadsItsLanguageAgainAfterTheOtherOne(t *testing.T) {
	replacement := string(subtitletrackstest.Matroska{Tracks: []subtitletrackstest.Track{
		englishTrack("Another cut of the film."), spanishTrack("Otra version.")}}.Bytes())
	for name, change := range map[string]func(t *testing.T, root string){
		"another video took the path": func(t *testing.T, root string) {
			writeFile(t, filepath.Join(root, dialogueVideo), replacement)
		},
		"both texts left": func(t *testing.T, root string) {
			if err := os.RemoveAll(filepath.Join(root, dialogueTitle, likenDirectory, dialogueDirectory)); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			first := newDialogueFilm(t, englishTrack("The tide is out."), spanishTrack("La marea esta baja."))
			first.work.dialogueLanguages = []string{"en"}
			second := first.anotherCluster(t, "es")
			first.run(t)
			second.walk(t, dialogueTitle)
			second.run(t)
			first.rest(t)
			second.walk(t, dialogueTitle)
			change(t, first.root)
			first.walk(t, dialogueTitle)
			first.run(t)

			second.walk(t, dialogueTitle)

			if got := second.gap(t); !slices.Equal(got, []string{dialogueVideo}) {
				t.Fatalf("gap = %v, want the film for the second cluster", got)
			}
			second.run(t)
			if got, want := second.texts(t), []string{"en track " + textIn("en"), "es track " + textIn("es")}; !slices.Equal(got, want) {
				t.Errorf("rows = %v, want %v", got, want)
			}
		})
	}
}

// A cluster whose Library turns the fact off reads a volume that another
// cluster writes to. Its Job then has no dialogue phase, so all it has is the
// walk, which finds each text and writes nothing.
func TestAReaderCatalogsTheTextOfTheWriter(t *testing.T) {
	writer := newDialogueFilm(t, englishTrack("The tide is out."))
	reader := writer.anotherCluster(t)
	reader.walk(t, dialogueTitle)
	if got := reader.texts(t); got != nil {
		t.Fatalf("rows = %v before the writer has read the film, want none", got)
	}
	writer.run(t)
	before := volumeListing(t, writer.root)

	reader.scanner().fullWalk(t.Context())

	if got, want := dialogueRowsOf(t, reader.agent), dialogueRowsOf(t, writer.agent); len(got) != 1 || !slices.Equal(got, want) {
		t.Errorf("the reader has %+v, want the writer's %+v", got, want)
	}
	if got := volumeListing(t, writer.root); !slices.Equal(got, before) {
		t.Errorf("the volume has %v after the reader, want %v", got, before)
	}
}

// volumeListing is each file of a volume with its size and modified time.
func volumeListing(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	if err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		files = append(files, fmt.Sprint(path, info.Size(), info.ModTime()))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return files
}

func TestTheStatusCountsTheDialogueOnlyWhereItRuns(t *testing.T) {
	off := false
	for _, test := range []struct {
		name     string
		dialogue LibraryDialogue
		want     map[string]int
	}{
		{name: "a library that states nothing", want: map[string]int{factDialogue: 7, factProbe: 2}},
		{name: "a library that turns it off", dialogue: LibraryDialogue{Enabled: &off}, want: map[string]int{factProbe: 2}},
	} {
		t.Run(test.name, func(t *testing.T) {
			library := studioMovies()
			library.Spec.Dialogue = test.dialogue
			seen := scanning()
			seen.report = &libraryReport{Gaps: map[string]int{factDialogue: 7, factProbe: 2}}

			if got := deriveLibraryStatus(library, seen, testNow).Gaps; !maps.Equal(got, test.want) {
				t.Errorf("status.gaps = %v, want %v", got, test.want)
			}
			if len(seen.report.Gaps) != 2 {
				t.Error("the status changed the report that the schedule reads")
			}
		})
	}
}

func TestANewLanguageOpensTheGap(t *testing.T) {
	tests := []struct {
		name string
		then []string
		want []string
		open bool
	}{
		{name: "a language the video has", then: []string{"en", "es"}, open: true,
			want: []string{"en track " + textIn("en"), "es track " + textIn("es")}},
		{name: "a language the video lacks", then: []string{"en", "fr"}, open: true, want: []string{"en track " + textIn("en")}},
		{name: "another order", then: []string{"en"}, want: []string{"en track " + textIn("en")}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			film := newDialogueFilm(t, englishTrack("The tide is out."), spanishTrack("La marea esta baja."))
			film.work.dialogueLanguages = []string{"en"}
			film.run(t)
			film.rest(t)
			film.work.dialogueLanguages = test.then

			film.walk(t, dialogueTitle)
			if got := film.gap(t); (got != nil) != test.open {
				t.Fatalf("gap = %v, want open = %v", got, test.open)
			}
			film.run(t)

			if got := film.texts(t); !slices.Equal(got, test.want) {
				t.Errorf("rows = %v, want %v", got, test.want)
			}
			film.walk(t, dialogueTitle)
			if got := film.gap(t); got != nil {
				t.Errorf("gap = %v, want none after the read", got)
			}
		})
	}
}

// Each link leads to a file outside the library that is not the fact's to
// write or to show.
func TestNothingFollowsALinkOutOfTheLibrary(t *testing.T) {
	const theirs = "1\n00:00:01,000 --> 00:00:02,000\nA person's own file.\n\n"
	tests := []struct {
		name string
		// The part of the text's path that is the link.
		link string
		rows []string
	}{
		// The rename that lands a text takes the place of the link itself.
		{name: "the text", link: textIn("en"), rows: []string{"en track " + textIn("en")}},
		{name: "the directory of the texts", link: dialogueTitle + "/.liken/dialogue"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			film := newDialogueFilm(t, englishTrack("The tide is out."))
			film.run(t)
			film.rest(t)
			outside := t.TempDir()
			victim := filepath.Join(outside, filepath.Base(textIn("en")))
			writeFile(t, victim, theirs)
			link := filepath.Join(film.root, test.link)
			if err := os.RemoveAll(link); err != nil {
				t.Fatal(err)
			}
			target := outside
			if filepath.Ext(link) != "" {
				target = victim
			}
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}

			film.walk(t, dialogueTitle)
			if got := film.texts(t); got != nil {
				t.Errorf("rows = %v, want none through the link", got)
			}
			film.run(t)

			if got := readFileString(t, victim); got != theirs {
				t.Errorf("the file outside the library is now %q", got)
			}
			if got := film.texts(t); !slices.Equal(got, test.rows) {
				t.Errorf("rows = %v, want %v", got, test.rows)
			}
			if got := film.gap(t); got != nil {
				t.Errorf("gap = %v, want none", got)
			}
		})
	}
}

func TestALedgerIsNotWrittenThroughALink(t *testing.T) {
	film := newDialogueFilm(t, englishTrack("The tide is out."))
	film.opensNoVideo(t)
	outside := filepath.Join(t.TempDir(), "records")
	records := filepath.Join(film.root, dialogueTitle, likenDirectory)
	if err := os.Rename(records, outside); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, records); err != nil {
		t.Fatal(err)
	}
	before := volumeListing(t, outside)

	film.run(t)

	if got := volumeListing(t, outside); !slices.Equal(got, before) {
		t.Errorf("the directory outside the library has %v, want %v", got, before)
	}
	if got := film.gap(t); got != nil {
		t.Errorf("gap = %v, want none until the next walk", got)
	}
}

// A library of links to videos that are elsewhere is an ordinary one. The text
// goes beside the link, in the library.
func TestAVideoThatIsALinkHasItsTextInTheLibrary(t *testing.T) {
	film := newDialogueFilm(t, englishTrack("The tide is out."))
	elsewhere := t.TempDir()
	video := filepath.Join(film.root, dialogueVideo)
	target := filepath.Join(elsewhere, "film.mkv")
	if err := os.Rename(video, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, video); err != nil {
		t.Fatal(err)
	}
	film.walk(t, dialogueTitle)

	film.run(t)

	if got, want := film.texts(t), []string{"en track " + textIn("en")}; !slices.Equal(got, want) {
		t.Errorf("rows = %v, want %v", got, want)
	}
	if entries, err := os.ReadDir(elsewhere); err != nil || len(entries) != 1 {
		t.Errorf("the folder of the video has %v, want only the video", entries)
	}
}

func TestAFilmThatLeftIsNotBroughtBack(t *testing.T) {
	tests := []struct{ name, left string }{
		{name: "the folder", left: dialogueTitle},
		{name: "the video", left: dialogueVideo},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			film := newDialogueFilm(t, englishTrack("The tide is out."))
			if err := os.RemoveAll(filepath.Join(film.root, test.left)); err != nil {
				t.Fatal(err)
			}

			film.run(t)

			var written []string
			_ = filepath.WalkDir(film.root, func(path string, _ fs.DirEntry, _ error) error {
				if strings.Contains(path, dialogueDirectory) || (test.left == dialogueTitle && path != film.root) {
					written = append(written, path)
				}
				return nil
			})
			if written != nil {
				t.Errorf("the fact wrote %v for a video that is gone", written)
			}
			if got := film.gap(t); got != nil {
				t.Errorf("gap = %v, want none until the next walk", got)
			}
		})
	}
}

// The state a container leaves when the kernel kills it in the middle of a
// video, which is the error it wrote before it opened the video.
func TestAKilledContainerLeavesTheVideoForADay(t *testing.T) {
	film := newDialogueFilm(t, englishTrack("The tide is out."))
	film.add(t, otherDialogueTitle, englishTrack("Nobody rows alone."))
	film.walk(t, otherDialogueTitle)
	video, err := film.work.dialogueVideoAt(dialogueVideo)
	if err != nil {
		t.Fatal(err)
	}
	if err := film.work.startDialogue(t.Context(), &video, []string{"en"}); err != nil {
		t.Fatal(err)
	}

	if got, want := film.gap(t), []string{otherDialogueTitle + "/" + otherDialogueTitle + ".mkv"}; !slices.Equal(got, want) {
		t.Errorf("gap of the restarted container = %v, want %v", got, want)
	}
	film.run(t)
	film.walk(t, dialogueTitle)
	if got := film.gap(t); got != nil {
		t.Errorf("gap after a walk = %v, want none for a day", got)
	}
	tomorrow, err := film.work.gaps(t.Context(), factDialogue, time.Now().Add(25*time.Hour))
	if err != nil || !slices.Equal(tomorrow, []string{dialogueVideo}) {
		t.Errorf("gap a day later = %v, %v, want the video again", tomorrow, err)
	}
}

// The text is a link to a file with the same words. The write takes the place
// of the link, so the next walk has a text to list and no read to ask for.
func TestALinkToTheSameTextIsReplacedOnce(t *testing.T) {
	film := newDialogueFilm(t, englishTrack("The tide is out."))
	film.run(t)
	film.rest(t)
	text, outside := filepath.Join(film.root, dialogueText), filepath.Join(t.TempDir(), "moved.srt")
	if err := os.Rename(text, outside); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, text); err != nil {
		t.Fatal(err)
	}
	film.walk(t, dialogueTitle)

	film.run(t)

	if got := film.gap(t); got != nil {
		t.Errorf("gap = %v, want none after the read", got)
	}
	if info, err := os.Lstat(text); err != nil || !info.Mode().IsRegular() {
		t.Errorf("the text is %v, %v, want a regular file", info.Mode(), err)
	}
}

// The text of a track that names no language stands for the language that the
// first cluster looks for. The second cluster is the one that finds it gone.
func TestATextOfNoNamedLanguageComesBack(t *testing.T) {
	unnamed := englishTrack("The tide is out.")
	unnamed.Language = "und"
	first := newDialogueFilm(t, unnamed, spanishTrack("La marea esta baja."))
	first.work.dialogueLanguages = []string{"en"}
	second := first.anotherCluster(t, "es")
	first.run(t)
	second.walk(t, dialogueTitle)
	second.run(t)
	first.rest(t)
	if err := os.Remove(filepath.Join(first.root, textIn(undeterminedLanguage))); err != nil {
		t.Fatal(err)
	}
	second.walk(t, dialogueTitle)
	second.run(t)

	first.walk(t, dialogueTitle)
	first.run(t)

	want := []string{" track " + textIn(undeterminedLanguage), "es track " + textIn("es")}
	if got := first.texts(t); !slices.Equal(got, want) {
		t.Errorf("rows = %q, want %q", got, want)
	}
	for _, cluster := range []dialogueFilm{first, second} {
		cluster.rest(t)
		if got := cluster.gap(t); got != nil {
			t.Errorf("gap = %v, want none for %v", got, cluster.work.dialogueLanguages)
		}
	}
}
