package main

// dialogueextract.go reads the text of a video for the dialogue fact: from a
// file on the volume, or from a subtitle track inside the video, which it
// writes as a file.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/library-operator/subtitletracks"
)

// Reads one text file on the volume into its entry.
func readDialogueText(folder, text, entry, tag, source string) (dialogueEntry, error) {
	absolute := filepath.Join(folder, text)
	_, modified, err := statFile(absolute)
	if err != nil {
		return dialogueEntry{}, err
	}
	data, err := readSubtitleFile(absolute)
	if err != nil {
		return dialogueEntry{}, err
	}
	cues := readSubtitleCues(absolute, data)
	return dialogueEntry{Path: entry, Language: tag, Text: text, Source: source, Modified: modified,
		Lines: len(cues), Evidence: countDialogue(cues), At: time.Now().UTC()}, nil
}

// Writes a track of the video as a text file for each language that has none.
// A video with text in none of the languages gives the text of a track that
// names no language, because many a file with one subtitle track names none.
// The answer keeps each language that was finished before an error.
func (e *enricher) extractTracks(ctx context.Context, video spokenVideo, missing []string, answer *dialogueAnswer) error {
	file, err := os.Open(filepath.Join(e.root, video.path))
	if err != nil {
		return err
	}
	answer.opened = file
	info, err := file.Stat()
	if err != nil {
		return err
	}
	answer.was = info
	// Each read is a few hundred bytes at a new place, so the kernel's read
	// ahead would fetch a hundred times what the reader takes. A volume that
	// refuses the advice still reads.
	_ = unix.Fadvise(int(file.Fd()), 0, 0, unix.FADV_RANDOM)

	tracks, err := subtitletracks.Open(ctx, file, info.Size())
	if errors.Is(err, subtitletracks.ErrFormat) {
		answer.missed, answer.unread = err, nil
		return nil
	}
	if err != nil {
		return err
	}
	answer.missed = missingTrack(tracks.Tracks, missing)
	take := func(tag string) error {
		track, held := dialogueTrack(tracks.Tracks, tag)
		if !held {
			return nil
		}
		text, err := e.writeDialogue(ctx, tracks, track, video, tag, answer)
		if errors.Is(err, subtitletracks.ErrFormat) || errors.Is(err, errNoLines) {
			answer.missed = err
			return nil
		}
		if err == nil {
			text.At = video.readAt()
			answer.texts = append(answer.texts, text)
		}
		return err
	}
	for at, tag := range missing {
		if err := take(tag); err != nil {
			return err
		}
		answer.unread = missing[at+1:]
	}
	if !answer.hasOwn() {
		return take("")
	}
	return nil
}

// errNoLines is a track that the index locates and that holds no words.
var errNoLines = errors.New("the track has no text")

// Why no track of a video has a language the fact looks for: the reader
// refuses the one there is, or there is none.
func missingTrack(tracks []subtitletracks.Track, wanted []string) error {
	for _, track := range tracks {
		tag := canonicalLanguage(track.Language)
		if track.Err != nil && !isCommentary(track) && (tag == "" || slices.Contains(wanted, tag)) {
			return track.Err
		}
	}
	return fmt.Errorf("no text track in %s", strings.Join(wanted, ", "))
}

// Reads one track and writes it as a SubRip file named for the video and the
// language. A film can leave the volume during the read, and a write would then
// bring its folder back, so the check is just before the write. Another film
// can take the path, and the words are not of that one.
func (e *enricher) writeDialogue(ctx context.Context, tracks *subtitletracks.File, track subtitletracks.Track,
	video spokenVideo, tag string, answer *dialogueAnswer) (dialogueEntry, error) {
	cues, err := tracks.Cues(ctx, track, dialogueReadsAtOnce)
	if err != nil {
		return dialogueEntry{}, err
	}
	if len(cues) == 0 {
		return dialogueEntry{}, errNoLines
	}
	text := filepath.Join(likenDirectory, dialogueDirectory, dialogueFileName(video.entry, tag))
	if err := refuseLinkBelow(video.folder, filepath.Dir(text)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return dialogueEntry{}, err
	}
	if err := answer.stillAt(filepath.Join(e.root, video.path)); err != nil {
		return dialogueEntry{}, err
	}
	if err := e.writer.writeInto(filepath.Join(video.folder, filepath.Dir(text)), filepath.Base(text), subtitletracks.SubRip(cues)); err != nil {
		return dialogueEntry{}, err
	}
	answer.written = append(answer.written, text)
	return readDialogueText(video.folder, text, video.entry, tag, dialogueFromTrack)
}
