package main

// dialoguefact.go is the dialogue fact: the words spoken in a video, as a text
// file that a screen can search (plan 111). A video with a subtitle file
// beside it has its text already, and the fact only reads that file. For any
// other, the fact reads a text subtitle track out of the video and writes it
// under .liken/dialogue/. It asks no provider and decodes nothing.
// subtitletracks finds each line through the index in the file, so one film
// costs a thousand or two small reads and not a read of the film.
//
// The ledger has one entry for each text, a subtitle file beside the video as
// well as an extracted one, so what the fact learns from the words has one
// place and the walk opens no text.

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const (
	// The name of the container that runs this fact.
	dialogueContainerName = "dialogue"
	// The languages the fact looks for, which every container that reads a
	// folder takes. The walk compares them with the ones a ledger answers for.
	libraryDialogueLanguagesVariable = "LIBRARY_DIALOGUE_LANGUAGES"
	// The directory under .liken that holds the extracted text.
	dialogueDirectory = "dialogue"
	// The language in the name of a text file whose track names none, which is
	// the ISO 639 code for that.
	undeterminedLanguage = "und"

	// How long the fact works through its gap before it reads the gap again.
	// The probe finishes a new film while this fact works through a backlog,
	// and the gap then has the film first.
	dialoguePassTime = 30 * time.Second
	// How many reads of one video are in flight at once. The time of a read is
	// the seek of the disk under the volume, and more reads at once take the
	// disk from a person who is watching a film.
	dialogueReadsAtOnce = 4
	// How long one video can take, so a volume that answers slowly does not
	// keep the Job open. A language that is finished by then keeps its text,
	// and the next day's try has the whole time for the rest. A second try that
	// is too short is the answer: the volume is too slow for that track.
	dialogueVideoTimeout = 5 * time.Minute

	// The index of a file, the places of its blocks, and the text of one track
	// are in memory at once, and one budget in subtitletracks bounds them for
	// the whole file. A film takes 18 MB in all.
	dialogueMemoryLimit = "128Mi"
)

// The codecs of a text subtitle track, by ffprobe's names.
var textSubtitleCodecs = []string{"subrip", "srt", "ass", "ssa", "webvtt", "mov_text", "text"}

// The gap: a main video with a subtitle file beside it or a text subtitle
// track inside it, that the fact has not answered for. The newest arrival is
// first, so a new film never waits for a backlog. An answer stands until the
// walk finds that the video or its text changed, and the walk then takes the
// attempt out of the rows (settlefacts.go), so no condition here compares the
// two.
func dialogueGapSQL() string {
	return `SELECT path FROM files ` +
		`WHERE library = ?1 AND type = '` + fileTypeVideo + `' AND role = '` + fileRolePrimary + `' AND present = 1 ` +
		`AND (path IN (SELECT path FROM streams WHERE streams.library = ?1 AND kind = '` + fileTypeSubtitle + `' ` +
		`AND codec IN ('` + strings.Join(textSubtitleCodecs, `','`) + `')) ` +
		`OR path IN (SELECT path FROM dialogue WHERE dialogue.library = ?1)) ` +
		`AND ` + gapClause(factDialogue, "path", `path NOT IN (SELECT item FROM attempts WHERE attempts.library = ?1 `+
		`AND `+attemptFactColumn+` = '`+factDialogue+`' AND result = '`+attemptFound+`')`) +
		` ORDER BY arrived DESC, path`
}

// One pass over the front of the gap. The rows are written once for each
// title at the end, because the rows of an episode come from a read of the
// whole series.
func (e *enricher) dialogueFact(ctx context.Context) error {
	paths, err := e.gaps(ctx, factDialogue, time.Now().UTC())
	if err != nil {
		return err
	}
	paths = slices.DeleteFunc(paths, func(path string) bool { return !e.inScope(path) })
	var folders []string
	read, found := 0, 0
	until := time.Now().Add(dialoguePassTime)
	var stopped error
	for at, path := range paths {
		if stopped = ctx.Err(); stopped != nil || !time.Now().Before(until) || !e.mayStartTitle() {
			break
		}
		folder, result, err := e.readDialogue(ctx, path)
		if errors.Is(err, unix.EROFS) {
			// No folder of a read-only volume takes a text, so the rest of the
			// gap waits for the next walk without a read.
			e.logf("the volume is read-only, so this library gets no dialogue that is not on it already")
			e.noteUnwritten(ctx, paths[at:])
			break
		}
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errDialogueRefused) || errors.Is(err, errVideoReplaced) {
			e.logf("left the dialogue of %s: %v", e.named(path), err)
			e.noteUnwritten(ctx, []string{path})
			continue
		}
		if err != nil {
			stopped = err
			break
		}
		read++
		if result == attemptFound {
			found++
		}
		if folder = e.titleFolder(folder); !slices.Contains(folders, folder) {
			folders = append(folders, folder)
		}
	}
	for _, folder := range folders {
		e.writeRows(factDialogue, folder, true)
	}
	if read > 0 {
		e.logf("read the dialogue of %d videos and found text for %d", read, found)
	}
	return stopped
}

// errDialogueRefused is a folder that did not take the ledger. The video is
// not read, because the folder would not take its text either.
var errDialogueRefused = errors.New("the folder takes no write")

// errVideoReplaced is a video that left its path while the fact read it. The
// words are of a file that is gone, and the next walk opens the gap for the one
// that is there.
var errVideoReplaced = errors.New("another file took the path during the read")

// One video: the texts beside it and the ones already extracted, then a read
// of the video for each language that has none, and the ledger. The error is a
// video that is gone or replaced, a folder that takes no write, or a shutdown.
// Any other failure is an attempt in the ledger.
func (e *enricher) readDialogue(ctx context.Context, path string) (folder, result string, err error) {
	video, err := e.dialogueVideoAt(path)
	if err != nil {
		return "", "", err
	}
	wanted := e.wantedLanguages()
	answer := dialogueAnswer{asked: wanted, unread: wanted}
	defer answer.close()
	if err := e.startDialogue(ctx, &video, wanted); err != nil {
		return "", "", err
	}
	missing, err := e.heldTexts(ctx, video, &answer)
	if err == nil && len(missing) > 0 {
		bounded, cancel := context.WithTimeout(ctx, e.dialogueTime)
		err = e.extractTracks(bounded, video, missing, &answer)
		cancel()
	}
	if ctx.Err() != nil {
		e.withdrawDialogue(ctx, video)
		return "", "", ctx.Err()
	}
	if err != nil {
		e.logf("could not read the dialogue of %s: %v", e.named(path), err)
	}
	result, err = e.finishDialogue(ctx, video, answer, err)
	return video.folder, result, err
}

// The languages the fact looks for. A container that a test builds names none.
func (e *enricher) wantedLanguages() []string {
	return dialogueLanguages(e.dialogueLanguages, nil)
}

// The languages the operator asks the fact for: the ones the household reads
// subtitles in, and where it states none, the library's.
func dialogueLanguages(subtitles, library []string) []string {
	var languages []string
	for _, list := range [][]string{subtitles, library} {
		for _, tag := range list {
			if tag = canonicalLanguage(tag); tag != "" && !slices.Contains(languages, tag) {
				languages = append(languages, tag)
			}
		}
		if len(languages) > 0 {
			return languages
		}
	}
	return []string{defaultLanguage}
}

func dialogueLanguagesEnv(library *Library, plan libraryJob, languages []string) []EnvVar {
	if !libraryRunsFact(library, factDialogue) {
		return nil
	}
	return []EnvVar{{Name: libraryDialogueLanguagesVariable,
		Value: strings.Join(dialogueLanguages(plan.subtitleLanguages, libraryLanguages(library, languages)), ",")}}
}
