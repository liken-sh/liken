package main

// dialogueread_test.go proves how the dialogue fact ends a read that is not
// whole: one that a shutdown stops, one that takes too long, and one that
// fails after an earlier one gave a text.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/library-operator/subtitletracks/subtitletrackstest"
)

// A person can have one film in two containers with the same name before the
// extension, and each one has the text of its own cut.
func TestTwoVideosOfOneNameHaveATextEach(t *testing.T) {
	film := newDialogueFilm(t, englishTrack("The tide is out."))
	other := filepath.Join(film.root, dialogueTitle, dialogueTitle+".mp4")
	track := englishTrack("The other cut.")
	track.Codec = ""
	data := string(subtitletrackstest.MP4{Tracks: []subtitletrackstest.Track{track}}.Bytes())
	writeFile(t, other, data)
	ledger, err := readLikenLedger(filepath.Dir(other), factProbe)
	if err != nil {
		t.Fatal(err)
	}
	ledger.Probes = append(ledger.Probes, probedFile{Path: filepath.Base(other), At: ledgerTime, Modified: modifiedOf(t, other),
		Size: int64(len(data)), Counted: true, ActiveAreaMeasurement: activeAreaMeasurement,
		Streams: []probedStream{{Kind: fileTypeVideo, Codec: "h264"}, {Kind: fileTypeSubtitle, Codec: "mov_text"}}})
	writeFactLedger(t, filepath.Dir(other), factProbe, ledger)
	film.walk(t, dialogueTitle)

	film.run(t)

	for name, want := range map[string]string{".mkv": "The tide is out.", ".mp4": "The other cut."} {
		text := filepath.Join(film.root, dialogueTitle, likenDirectory, dialogueDirectory, dialogueTitle+name+".en.srt")
		if got, _ := os.ReadFile(text); !strings.Contains(string(got), want) {
			t.Errorf("the text of the %s file is %q, want %q", name, got, want)
		}
	}
}

// A shutdown says nothing about the video, so the attempt that a read had
// begun goes, and the one before it is back.
func TestAShutdownTakesBackTheStartedRead(t *testing.T) {
	earlier := likenAttempt{Path: dialogueTitle + ".mkv", At: time.Now().Add(-time.Hour).UTC().Truncate(time.Second),
		Result: attemptPartial, Languages: []string{"es"}}
	for name, last := range map[string][]likenAttempt{"a first read": nil, "a later one": {earlier}} {
		t.Run(name, func(t *testing.T) {
			film := newDialogueFilm(t, englishTrack("The tide is out."))
			writeFactLedger(t, filepath.Join(film.root, dialogueTitle), factDialogue, likenLedger{Attempts: last})
			video, err := film.work.dialogueVideoAt(dialogueVideo)
			if err != nil {
				t.Fatal(err)
			}
			if err := film.work.startDialogue(t.Context(), &video, []string{"en"}); err != nil {
				t.Fatal(err)
			}
			stopped, stop := context.WithCancel(t.Context())
			stop()

			film.work.withdrawDialogue(stopped, video)

			if got := film.ledger(t).Attempts; len(got) != len(last) || (len(last) > 0 && got[0].Result != attemptPartial) {
				t.Errorf("attempts = %+v, want %+v", got, last)
			}
			if got := film.gap(t); !slices.Equal(got, []string{dialogueVideo}) {
				t.Errorf("gap = %v, want the video at once", got)
			}
		})
	}
}

// stopsAt is a context that ends when a file is on the volume, so a test can
// stop a read after it has begun.
type stopsAt struct {
	context.Context
	file string
}

func (s stopsAt) Err() error {
	if exists(s.file) {
		return context.Canceled
	}
	return s.Context.Err()
}

func TestAReadThatAShutdownStopsLeavesNoAttempt(t *testing.T) {
	film := newDialogueFilm(t, englishTrack("The tide is out."))
	stopping := stopsAt{Context: t.Context(), file: filepath.Join(film.root, dialogueTitle, likenDirectory, factDialogue+".yaml")}

	_, _, err := film.work.readDialogue(stopping, dialogueVideo)

	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want the shutdown", err)
	}
	if got := film.ledger(t).Attempts; len(got) != 0 {
		t.Errorf("attempts = %+v, want none", got)
	}
	if got := film.gap(t); !slices.Equal(got, []string{dialogueVideo}) {
		t.Errorf("gap = %v, want the video at once", got)
	}
}

// slowLog takes longer than a pass to write a line, which stands for a video
// that takes that long.
type slowLog struct{}

func (slowLog) Write(line []byte) (int, error) {
	time.Sleep(dialoguePassTime + time.Second)
	return len(line), nil
}

// A pass ends after a while with the gap unread, so the next one starts with a
// film that arrived in the meantime.
func TestAPassEndsBeforeItsGapDoes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		film := newDialogueFilm(t, englishTrack("The tide is out."))
		film.add(t, otherDialogueTitle, englishTrack("Nobody rows alone."))
		film.walk(t, otherDialogueTitle)
		film.opensNoVideo(t)
		film.work.log = slowLog{}

		film.run(t)

		if got, want := film.gap(t), []string{otherDialogueTitle + "/" + otherDialogueTitle + ".mkv"}; !slices.Equal(got, want) {
			t.Errorf("gap = %v, want %v for the next pass", got, want)
		}
	})
}

// The first read that is too slow keeps what it has and waits a day for the
// rest. The second one says that the volume is too slow, so a volume that never
// gives a track costs no read every day.
func TestAReadThatTakesTooLong(t *testing.T) {
	tests := []struct {
		name        string
		sidecar     bool
		first, then string
	}{
		{name: "with nothing finished", first: attemptError, then: attemptNothing},
		{name: "with another language finished", sidecar: true, first: attemptPartial, then: attemptFound},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			film := newDialogueFilm(t, englishTrack("The tide is out."))
			film.work.dialogueLanguages = []string{"en", "es"}
			texts := 0
			if test.sidecar {
				writeFile(t, filepath.Join(film.root, dialogueTitle, dialogueTitle+".es.srt"), oneLineOfText)
				film.walk(t, dialogueTitle)
				texts = 1
			}
			film.work.dialogueTime = time.Nanosecond

			for _, want := range []string{test.first, test.then} {
				if _, _, err := film.work.readDialogue(t.Context(), dialogueVideo); err != nil {
					t.Fatal(err)
				}

				ledger := film.ledger(t)
				if got := ledger.Attempts[0]; got.Result != want || got.Reason != dialogueTooSlow || len(ledger.Dialogue) != texts {
					t.Errorf("attempt = %s %q with %d texts, want %s with %d", got.Result, got.Reason, len(ledger.Dialogue), want, texts)
				}
			}
		})
	}
}

func TestALanguageThatWasTooSlowIsReadTheNextDay(t *testing.T) {
	film := newDialogueFilm(t, englishTrack("The tide is out."))
	film.work.dialogueTime = time.Nanosecond
	if _, _, err := film.work.readDialogue(t.Context(), dialogueVideo); err != nil {
		t.Fatal(err)
	}
	film.work.dialogueTime = dialogueVideoTimeout

	film.run(t)

	if got, want := film.texts(t), []string{"en track " + dialogueText}; !slices.Equal(got, want) {
		t.Errorf("rows = %v, want %v", got, want)
	}
}

// A refresh reads the video again, and a video that does not open then loses
// nothing that the first read gave.
func TestAReadThatFailsKeepsTheEarlierText(t *testing.T) {
	film := newDialogueFilm(t, englishTrack("The tide is out."))
	film.run(t)
	film.rest(t)
	film.work.refresh = reopenTimes{Refresh: refreshTimes{factDialogue: time.Now().Add(-time.Minute)}}
	film.opensNoVideo(t)

	film.run(t)

	if got := film.ledger(t).Attempts[0].Result; got != attemptError {
		t.Fatalf("attempt = %q, want %q", got, attemptError)
	}
	if got, want := film.texts(t), []string{"en track " + dialogueText}; !slices.Equal(got, want) {
		t.Errorf("rows = %v, want %v", got, want)
	}
}

// Each change to a text opens the gap at the next walk. An error waits out its
// day first, so a text that does not open is not read on every walk.
func TestAChangedTextOpensTheGap(t *testing.T) {
	tests := []struct {
		name string
		text string
		// The result the ledger has when the text changes.
		result string
		open   bool
	}{
		{name: "an extracted text", text: dialogueText, result: attemptFound, open: true},
		{name: "a subtitle file", text: dialogueSidecar, result: attemptFound, open: true},
		{name: "a subtitle file after an error", text: dialogueSidecar, result: attemptError},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			film := newDialogueFilm(t, englishTrack("The tide is out."))
			if test.text == dialogueSidecar {
				writeFile(t, filepath.Join(film.root, dialogueSidecar), oneLineOfText)
				film.walk(t, dialogueTitle)
			}
			film.run(t)
			ledger := film.ledger(t)
			ledger.Attempts[0].Result = test.result
			writeFactLedger(t, filepath.Join(film.root, dialogueTitle), factDialogue, ledger)
			film.rest(t)
			setModified(t, filepath.Join(film.root, test.text), time.Now().Add(time.Minute))

			film.walk(t, dialogueTitle)

			if got := film.gap(t); (got != nil) != test.open {
				t.Errorf("gap = %v, want open = %v", got, test.open)
			}
		})
	}
}

func TestANarrowJobReadsOnlyItsFolders(t *testing.T) {
	film := newDialogueFilm(t, englishTrack("The tide is out."))
	film.work.scopes = []string{otherDialogueTitle}

	film.run(t)

	if got := film.ledger(t).Attempts; len(got) != 0 {
		t.Errorf("attempts = %+v, want none outside the folders of the Job", got)
	}
}

// One subtitle file reads and the next one does not. The unreadable one waits
// a day like any other error, and the readable one is a text.
func TestAnUnreadableSubtitleFileWaitsADay(t *testing.T) {
	for _, language := range []string{"da", "fr"} {
		t.Run(language, func(t *testing.T) {
			film := newDialogueFilm(t, englishTrack("The tide is out."))
			writeFile(t, filepath.Join(film.root, dialogueSidecar), oneLineOfText)
			unreadable := filepath.Join(film.root, dialogueTitle, dialogueTitle+"."+language+".srt")
			writeFile(t, unreadable, oneLineOfText)
			if err := os.Chmod(unreadable, 0); err != nil {
				t.Fatal(err)
			}
			film.walk(t, dialogueTitle)

			film.run(t)

			if got := film.gap(t); got != nil {
				t.Errorf("gap = %v, want none for a day", got)
			}
			film.walk(t, dialogueTitle)
			if got := film.gap(t); got != nil {
				t.Errorf("gap = %v after a walk, want none for a day", got)
			}
			ledger := film.ledger(t)
			if len(ledger.Attempts) != 1 || ledger.Attempts[0].Result != attemptPartial || len(ledger.Dialogue) != 1 || ledger.Dialogue[0].Language != "en" {
				t.Errorf("ledger = %+v, want the readable file and a partial attempt", ledger)
			}
		})
	}
}

// A subtitle file can end the container as a video can, so the attempt is on
// the volume before the file is read. The pipe holds the read open.
func TestTheAttemptIsWrittenBeforeASubtitleFileIsRead(t *testing.T) {
	film := newDialogueFilm(t, englishTrack("The tide is out."))
	beside := filepath.Join(film.root, dialogueSidecar)
	writeFile(t, beside, oneLineOfText)
	film.walk(t, dialogueTitle)
	if err := os.Remove(beside); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(beside, 0o600); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- film.work.dialogueFact(t.Context()) }()
	pipe, err := os.OpenFile(beside, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}

	during := film.ledger(t).Attempts

	if _, err := pipe.WriteString(oneLineOfText); err != nil {
		t.Fatal(err)
	}
	pipe.Close()
	if err := <-ended; err != nil {
		t.Fatal(err)
	}
	if len(during) != 1 || during[0].Result != attemptError || during[0].Reason != dialogueUnfinished {
		t.Errorf("attempts during the read = %+v, want the started one", during)
	}
	if got := film.ledger(t).Attempts; len(got) != 1 || got[0].Result != attemptFound {
		t.Errorf("attempts after it = %+v, want a found one", got)
	}
}

// Another film takes the path while the fact reads the first one, before or
// after the text is written. The words of the first are not the second's.
func TestAVideoReplacedDuringItsReadGivesNoText(t *testing.T) {
	for name, afterTheText := range map[string]bool{"before the text": false, "after the text": true} {
		t.Run(name, func(t *testing.T) {
			film := newDialogueFilm(t, englishTrack("The tide is out."))
			path := filepath.Join(film.root, dialogueVideo)
			next := path + ".next"
			writeFile(t, next, string(subtitletrackstest.Matroska{Tracks: []subtitletrackstest.Track{englishTrack("The tide is in!!")}}.Bytes()))
			if err := os.Chtimes(next, time.Now(), time.Unix(modifiedOf(t, path), 0)); err != nil {
				t.Fatal(err)
			}
			replaced := context.Context(t.Context())
			if afterTheText {
				replaced = &swapsAt{Context: t.Context(), file: filepath.Join(film.root, dialogueText), swap: func() { _ = os.Rename(next, path) }}
			} else {
				replaced = &swapsAt{Context: t.Context(), file: filepath.Join(film.root, dialogueTitle, likenDirectory, factDialogue+".yaml"),
					opened: path, swap: func() { _ = os.Rename(next, path) }}
			}

			if err := film.work.dialogueFact(replaced); err != nil {
				t.Fatal(err)
			}

			if ledger := film.ledger(t); len(ledger.Attempts) != 0 || len(ledger.Dialogue) != 0 {
				t.Errorf("ledger = %+v, want no answer about the video that left", ledger)
			}
			if exists(filepath.Join(film.root, dialogueText)) {
				t.Error("the text of the video that left is on the volume")
			}
			if got := film.gap(t); got != nil {
				t.Errorf("gap = %v, want none until the next walk", got)
			}
			film.walk(t, dialogueTitle)
			film.run(t)
			if got := readFileString(t, filepath.Join(film.root, dialogueText)); !strings.Contains(got, "The tide is in!!") {
				t.Errorf("text = %q, want the words of the video that is there", got)
			}
		})
	}
}

// The new video lands between the fact's last look at the path and its ledger.
// The answer has the time its read began, so the next walk finds it stale.
func TestAnAnswerIsAsOldAsItsRead(t *testing.T) {
	film := newDialogueFilm(t, englishTrack("The tide is out."))
	video, err := film.work.dialogueVideoAt(dialogueVideo)
	if err != nil {
		t.Fatal(err)
	}
	if err := film.work.startDialogue(t.Context(), &video, []string{"en"}); err != nil {
		t.Fatal(err)
	}
	video.started.At = video.started.At.Add(-time.Minute)
	answer := dialogueAnswer{asked: []string{"en"}}
	defer answer.close()
	if err := film.work.extractTracks(t.Context(), video, answer.asked, &answer); err != nil {
		t.Fatal(err)
	}
	if _, err := film.work.finishDialogue(t.Context(), video, answer, nil); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(film.root, dialogueVideo), string(subtitletrackstest.Matroska{
		Tracks: []subtitletrackstest.Track{englishTrack("Another cut of the film.")}}.Bytes()))

	film.walk(t, dialogueTitle)

	if got := film.gap(t); !slices.Equal(got, []string{dialogueVideo}) {
		t.Errorf("gap = %v, want the video that is there", got)
	}
}

// swapsAt is a context that changes the volume once: when a file is on it, and
// where opened names a path, once this process has that open as well.
type swapsAt struct {
	context.Context
	file   string
	opened string
	swap   func()
	once   sync.Once
}

func (s *swapsAt) Err() error {
	if exists(s.file) && (s.opened == "" || isOpenHere(s.opened)) {
		s.once.Do(s.swap)
	}
	return s.Context.Err()
}

func isOpenHere(path string) bool {
	entries, _ := os.ReadDir("/proc/self/fd")
	return slices.ContainsFunc(entries, func(entry os.DirEntry) bool {
		target, _ := os.Readlink(filepath.Join("/proc/self/fd", entry.Name()))
		return target == path
	})
}

func TestAShutdownDoesNotBringBackAFilmThatLeft(t *testing.T) {
	film := newDialogueFilm(t, englishTrack("The tide is out."))
	video, err := film.work.dialogueVideoAt(dialogueVideo)
	if err != nil {
		t.Fatal(err)
	}
	if err := film.work.startDialogue(t.Context(), &video, []string{"en"}); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(film.root, dialogueTitle)); err != nil {
		t.Fatal(err)
	}

	film.work.withdrawDialogue(t.Context(), video)

	if exists(filepath.Join(film.root, dialogueTitle)) {
		t.Error("the folder of the film is back")
	}
}
