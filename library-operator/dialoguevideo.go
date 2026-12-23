package main

// dialoguevideo.go is what the dialogue fact holds about one video while it
// reads it, and the ledger it reads from and writes to. The folder can belong
// to another cluster as well, which can look for other languages, so the fact
// takes out only what it knows to be wrong.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"golang.org/x/sys/unix"
)

const (
	// The reason in the ledger of a video that a container opened and did not
	// finish. A container that the kernel kills writes nothing more, so this is
	// what it leaves.
	dialogueUnfinished = "the last read of this video did not finish"
	// The reason of a video that took the whole time it had.
	dialogueTooSlow = "the volume did not give the whole text in the time one video has"
	// How long a container that stops can take to write its ledger back.
	dialogueWithdrawTimeout = 5 * time.Second
)

// One text of one video, keyed by the video's entry path. Text is the file
// relative to the folder of the ledger, Modified is that file's modified time
// when the fact read it, and Lines is how many lines it holds. The
// evidence is what the words say about a theme of the calendar.
type dialogueEntry struct {
	Path     string    `yaml:"path"`
	Language string    `yaml:"language,omitempty"`
	Text     string    `yaml:"text"`
	Source   string    `yaml:"source"`
	Modified int64     `yaml:"modified"`
	Lines    int       `yaml:"lines"`
	At       time.Time `yaml:"at"`

	Evidence dialogueEvidence `yaml:",inline"`
}

// One video while the fact reads it.
type spokenVideo struct {
	path   string
	folder string
	entry  string
	// The texts the ledger had when the read began, and its attempt, which is
	// empty where it had none.
	held []dialogueEntry
	last likenAttempt
	// The second before which a text belongs to an earlier file at the path.
	earlier int64
	// The attempt that says the read has begun, once it has.
	started likenAttempt
}

// What the fact learned about one video.
type dialogueAnswer struct {
	texts []dialogueEntry
	// The languages the fact was asked for, and the ones of them with no
	// answer.
	asked  []string
	unread []string
	// Why the video gave no text.
	missed error
	// The video as the read opened it, which stays open until the ledger has
	// the answer, and nothing where the texts on the volume were enough. An
	// open file keeps its inode number on a network filesystem that makes them
	// up.
	opened *os.File
	was    fs.FileInfo
	// The files this read wrote.
	written []string
}

func (a *dialogueAnswer) close() {
	if a.opened != nil {
		a.opened.Close()
	}
}

// Whether the path still has the video that the read opened.
func (a *dialogueAnswer) stillAt(path string) error {
	now, err := os.Stat(path)
	if err != nil || a.opened == nil {
		return err
	}
	if !os.SameFile(a.was, now) || now.Size() != a.was.Size() || !now.ModTime().Equal(a.was.ModTime()) {
		return errVideoReplaced
	}
	return nil
}

func (e *enricher) dialogueVideoAt(path string) (spokenVideo, error) {
	absolute := filepath.Join(e.root, path)
	folder, entry := likenFolderFor(e.kind, absolute)
	video := spokenVideo{path: path, folder: folder, entry: entry}
	// Without this, the ledger brings back the folder of a film that left.
	if _, err := os.Stat(absolute); err != nil {
		return video, refusedUnlessGone(err)
	}
	if err := refuseLinkBelow(folder, likenDirectory); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return video, fmt.Errorf("%w: %w", errDialogueRefused, err)
	}
	ledger, err := readLikenLedger(folder, factDialogue)
	if err != nil {
		return video, fmt.Errorf("%w: %w", errDialogueRefused, err)
	}
	if video.earlier, err = earlierFileAt(e.kind, absolute); err != nil {
		return video, refusedUnlessGone(err)
	}
	for _, held := range ledger.Dialogue {
		if held.Path == entry {
			video.held = append(video.held, held)
		}
	}
	for _, attempt := range ledger.Attempts {
		if attempt.Path == entry && attempt.At.Unix() >= video.earlier {
			video.last = attempt
		}
	}
	return video, nil
}

func refusedUnlessGone(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return fmt.Errorf("%w: %w", errDialogueRefused, err)
}

// The time of an answer is when its read began. A file that takes the path after
// that is a later one, so the walk drops the answer even where the file came
// too late for the fact to see.
func (v spokenVideo) readAt() time.Time {
	if v.started.At.IsZero() {
		return time.Now().UTC()
	}
	return v.started.At
}

// Whether the ledger has a text of a language, on the volume or not.
func (v spokenVideo) names(tag string) bool {
	return slices.ContainsFunc(v.held, func(held dialogueEntry) bool { return held.Language == tag })
}

// The languages with an answer that this cluster does not look for.
func (v spokenVideo) othersAsked(wanted []string) []string {
	return slices.DeleteFunc(slices.Clone(v.last.Languages), func(tag string) bool { return slices.Contains(wanted, tag) })
}

// The texts of a video that are on the volume: each subtitle file beside it,
// and each one an earlier run extracted from this same video. It returns the
// languages that only the video itself can answer for. A new count of the
// words, or a language that another cluster asked for, then reads small files
// and not the video. A refresh asks for the video.
func (e *enricher) heldTexts(ctx context.Context, video spokenVideo, answer *dialogueAnswer) (missing []string, err error) {
	beside, err := e.catalog.sidecarsOf(ctx, e.library, video.path)
	if err != nil {
		return nil, err
	}
	var failed error
	for _, row := range beside {
		text, err := readDialogueText(video.folder, relativePath(video.folder, filepath.Join(e.root, row.Text)),
			video.entry, row.Language, dialogueFromSidecar)
		// The file left after the walk listed it. The next walk drops its row.
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			failed = err
			continue
		}
		answer.texts = append(answer.texts, text)
	}
	if failed != nil {
		return nil, failed
	}
	refreshed := refreshSeconds(e.refresh.of(factDialogue).refresh, time.Now())
	others := len(video.othersAsked(answer.asked)) > 0
	ours := len(answer.texts) > 0
	for _, held := range video.held {
		ownLanguage := slices.Contains(answer.asked, held.Language)
		unnamed := held.Language == ""
		if held.Source != dialogueFromTrack || held.At.Unix() < video.earlier || answer.has(held.Language) ||
			!(ownLanguage || others || unnamed && !ours) ||
			(ownLanguage || unnamed) && held.At.Unix() < refreshed || !isExtractedDialogue(held.Text) ||
			refuseLinkBelow(video.folder, held.Text) != nil {
			continue
		}
		text, err := readDialogueText(video.folder, held.Text, video.entry, held.Language, dialogueFromTrack)
		if err != nil {
			continue
		}
		text.At = held.At
		answer.texts = append(answer.texts, text)
		ours = ours || ownLanguage || unnamed
	}
	// A language that this same video was asked for, and that its ledger has
	// no text of, is not in the video.
	answered := ours && video.last.At.Unix() >= refreshed
	for _, tag := range answer.asked {
		if !answer.has(tag) && !(answered && slices.Contains(video.last.Languages, tag) && !video.names(tag)) {
			missing = append(missing, tag)
		}
	}
	answer.unread = missing
	return missing, nil
}

func (a *dialogueAnswer) has(tag string) bool {
	return slices.ContainsFunc(a.texts, func(text dialogueEntry) bool { return text.Language == tag })
}

// Whether the video has a text that this cluster looks for, which a text in
// another cluster's language is not.
func (a *dialogueAnswer) hasOwn() bool {
	return slices.ContainsFunc(a.texts, func(text dialogueEntry) bool {
		return text.Source == dialogueFromSidecar || text.Language == "" || slices.Contains(a.asked, text.Language)
	})
}

// startDialogue writes the attempt that a read of the video has begun, as an
// error, before the fact opens the video or a text of it. A file that ends the
// container then has its error on
// the volume and in the catalog, so the restarted container and the next Job
// go on with the next video, and this one waits a day.
//
// It is also the test of the folder. A folder that does not take this write
// does not take the text, so the video is not read.
func (e *enricher) startDialogue(ctx context.Context, video *spokenVideo, missing []string) error {
	started := likenAttempt{Path: video.entry, At: time.Now().UTC(), Result: attemptError, Reason: dialogueUnfinished,
		Languages: slices.DeleteFunc(slices.Clone(video.last.Languages), func(tag string) bool { return slices.Contains(missing, tag) })}
	if err := e.writer.updateLikenLedger(video.folder, factDialogue, func(ledger *likenLedger) {
		ledger.noteAttempt(started)
	}); err != nil {
		return refusedWrite(err)
	}
	video.started = started
	e.noteUnwritten(ctx, []string{video.path})
	return nil
}

func refusedWrite(err error) error {
	if errors.Is(err, unix.EROFS) {
		return err
	}
	return fmt.Errorf("%w: %w", errDialogueRefused, err)
}

// withdrawDialogue takes back the attempt of a read that a shutdown stopped,
// because the video did nothing wrong and the next Job can read it at once.
func (e *enricher) withdrawDialogue(ctx context.Context, video spokenVideo) {
	if video.started.At.IsZero() {
		return
	}
	// The write would bring back the folder of a film that left.
	if _, err := os.Stat(filepath.Join(e.root, video.path)); errors.Is(err, fs.ErrNotExist) {
		return
	}
	bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), dialogueWithdrawTimeout)
	defer cancel()
	if err := e.writer.updateLikenLedger(video.folder, factDialogue, func(ledger *likenLedger) {
		ledger.Attempts = slices.DeleteFunc(ledger.Attempts, func(attempt likenAttempt) bool {
			return attempt.Path == video.entry && attempt.At.Equal(video.started.At)
		})
		if !video.last.At.IsZero() {
			ledger.noteAttempt(video.last)
		}
	}); err != nil {
		e.logf("could not take back the dialogue attempt of %s: %v", e.named(video.path), err)
		return
	}
	e.forgetStarted(bounded, video)
}

// The row of a started read goes as soon as the ledger has the answer. The
// rows of the folder are written at the end of the pass, and a container that
// dies before that leaves the video in the gap, where the texts on the volume
// answer it.
func (e *enricher) forgetStarted(ctx context.Context, video spokenVideo) {
	if video.started.At.IsZero() {
		return
	}
	if _, err := e.catalog.DeleteAttempts(ctx, e.library, []attemptKey{{Item: video.path, Fact: factDialogue}}); err != nil {
		e.logf("could not remove the %s attempt row of %s: %v", factDialogue, e.named(video.path), err)
	}
}

// The error attempt of each video that has none on the volume, straight into
// the catalog, so the video leaves the front of the gap for a day. The next
// walk takes the row out, because the volume holds no such attempt.
func (e *enricher) noteUnwritten(ctx context.Context, paths []string) {
	rows := make([]attemptRow, len(paths))
	for at, path := range paths {
		rows[at] = attemptRow{Library: e.library, Item: path, Fact: factDialogue, At: time.Now().Unix(), Result: attemptError}
	}
	if err := e.writeAttemptRows(ctx, rows); err != nil {
		e.logf("could not write the %s attempt rows of %d videos: %v", factDialogue, len(rows), err)
	}
}

// finishDialogue writes the texts and the attempt to the ledger, and removes
// each extracted file that no entry names now. A video that was replaced during
// the read gets no answer, and the texts of it go.
func (e *enricher) finishDialogue(ctx context.Context, video spokenVideo, answer dialogueAnswer, failed error) (string, error) {
	attempt := answer.attempt(video, failed)
	if err := answer.stillAt(filepath.Join(e.root, video.path)); errors.Is(err, errVideoReplaced) {
		e.withdrawDialogue(ctx, video)
		e.removeTexts(video, answer.written)
		return "", err
	} else if errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	// A text of no named language stands for the video only while no language
	// this household reads has one, and another cluster can still want it.
	if len(video.othersAsked(answer.asked)) == 0 && slices.ContainsFunc(answer.texts, func(text dialogueEntry) bool { return text.Language != "" }) {
		answer.texts = slices.DeleteFunc(answer.texts, func(text dialogueEntry) bool {
			return text.Language == "" && text.Source == dialogueFromTrack
		})
	}
	var dropped []string
	if err := e.writer.updateLikenLedger(video.folder, factDialogue, func(ledger *likenLedger) {
		dropped = ledger.noteDialogue(video, answer.texts, failed == nil)
		ledger.noteAttempt(attempt)
	}); err != nil {
		return "", refusedWrite(err)
	}
	e.tallies.add(tallyAttempts, 1, "fact", factDialogue, "result", attempt.Result)
	e.forgetStarted(ctx, video)
	e.removeTexts(video, dropped)
	return attempt.Result, nil
}

func (e *enricher) removeTexts(video spokenVideo, texts []string) {
	for _, text := range texts {
		if err := e.writer.removeDialogueText(video.folder, text); err != nil && !errors.Is(err, fs.ErrNotExist) {
			e.logf("could not remove an earlier text of %s: %v", e.named(video.path), err)
		}
	}
}

// The attempt an answer makes. Its languages are every one that this video has
// answered for, whichever cluster asked, so a cluster that adds a language
// reads the video again and no cluster reads it for the other's.
func (a dialogueAnswer) attempt(video spokenVideo, failed error) likenAttempt {
	attempt := likenAttempt{Path: video.entry, At: video.readAt(), Result: attemptNothing}
	if len(a.texts) > 0 {
		attempt.Result = attemptFound
	} else if a.missed != nil {
		attempt.Reason = a.missed.Error()
	}
	unread := a.unread
	if failed != nil {
		attempt.Reason = failed.Error()
		tooSlow := errors.Is(failed, context.DeadlineExceeded)
		if tooSlow {
			attempt.Reason = dialogueTooSlow
		}
		if tooSlow && video.last.Reason == dialogueTooSlow {
			unread = nil
		} else if attempt.Result = attemptError; len(a.texts) > 0 {
			attempt.Result = attemptPartial
		}
	}
	attempt.Languages = slices.DeleteFunc(slices.Clone(a.asked), func(tag string) bool { return slices.Contains(unread, tag) })
	// A text that left takes its answer with it, so the cluster that wants it
	// reads the video again. A text of no named language is the answer to each
	// language that has no text.
	unnamedLeft := video.names("") && !a.has("")
	for _, tag := range video.othersAsked(a.asked) {
		if a.has(tag) || !video.names(tag) && !unnamedLeft {
			attempt.Languages = append(attempt.Languages, tag)
		}
	}
	return attempt
}

// The texts of one video replace the ones the ledger had when the read began.
// A text that another cluster wrote since then stays, and so does every text
// where the read was not whole. The answer is each file the fact extracted
// earlier that no entry of the video names now.
func (l *likenLedger) noteDialogue(video spokenVideo, texts []dialogueEntry, whole bool) (dropped []string) {
	l.Dialogue = slices.DeleteFunc(l.Dialogue, func(held dialogueEntry) bool {
		if held.Path != video.entry {
			return false
		}
		seen := slices.ContainsFunc(video.held, func(entry dialogueEntry) bool {
			return entry.Text == held.Text && entry.At.Equal(held.At)
		})
		if !slices.ContainsFunc(texts, func(text dialogueEntry) bool { return text.Language == held.Language }) && !(whole && seen) {
			return false
		}
		if held.Source == dialogueFromTrack &&
			!slices.ContainsFunc(texts, func(text dialogueEntry) bool { return text.Text == held.Text }) {
			dropped = append(dropped, held.Text)
		}
		return true
	})
	l.Dialogue = append(l.Dialogue, texts...)
	return dropped
}
