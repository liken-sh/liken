package main

// dialoguefiles.go is the text files under .liken/dialogue/: their names, the
// ones whose video is gone (plan 101). The dialogue fact alone writes there, so
// a name in that directory is the operator's own file. The doors that remove
// one are in volumewrite.go.

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The extension of an extracted text.
const dialogueExtension = ".srt"

// The name has the whole file name of the video, because a folder can have one
// film in two containers whose names differ only in the extension.
func dialogueFileName(video, tag string) string {
	if tag == "" {
		tag = undeterminedLanguage
	}
	return filepath.Base(video) + "." + tag + dialogueExtension
}

// Whether a ledger's path is a file the fact writes. A folder can arrive from
// anywhere with a ledger inside it, and a screen opens the path of a row, so
// a path that leaves the directory names nothing.
func isExtractedDialogue(text string) bool {
	name := filepath.Base(text)
	_, ok := dialogueVideoName(name)
	return ok && text == filepath.Join(likenDirectory, dialogueDirectory, name)
}

// The file name of the video a text file is for, and false for a name the fact
// does not write.
func dialogueVideoName(name string) (string, bool) {
	stem, isText := strings.CutSuffix(name, dialogueExtension)
	video := stripAnyExtension(stem)
	return video, isText && video != stem && isPresentVideo(video) && !skipName(name) && !isPartialName(name)
}

// refuseLinkBelow is an error where any part of a path below a folder is a
// symbolic link, because a link can lead out of the library, to a file that is
// not the operator's to write, remove, or show.
func refuseLinkBelow(folder, path string) error {
	at := folder
	for _, part := range splitPath(path) {
		at = filepath.Join(at, part)
		info, err := os.Lstat(at)
		if err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("refusing to go through %s: it is a symbolic link", at)
		}
	}
	return nil
}

// The text files in one folder's .liken/dialogue directory.
func extractedDialogue(dir string) []string {
	entries, err := os.ReadDir(filepath.Join(dir, likenDirectory, dialogueDirectory))
	if err != nil {
		return nil
	}
	var texts []string
	for _, entry := range entries {
		if _, ok := dialogueVideoName(entry.Name()); ok && entry.Type().IsRegular() {
			texts = append(texts, entry.Name())
		}
	}
	return texts
}

// Whether no video among a directory's entries is the one this text file is
// for, in any case, and under any name that a move gives it.
func dialogueOrphaned(entries []os.DirEntry, text string) bool {
	name, ok := dialogueVideoName(text)
	return ok && !slices.ContainsFunc(entries, func(entry os.DirEntry) bool {
		video, held := videoName(entry.Name())
		return held && !entry.IsDir() && strings.EqualFold(video, name)
	})
}
