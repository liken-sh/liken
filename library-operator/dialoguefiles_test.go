package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The text of the old release, by its name in the folder and by its path.
const (
	oldText     = "The Long Survey (1961) Bluray-1080p.mkv.en.srt"
	oldTextFile = ".liken/dialogue/" + oldText
)

func TestTheDialogueDoorRemovesOnlyTheTextOfAGoneVideo(t *testing.T) {
	tests := []struct {
		name    string
		files   []string
		removed bool
	}{
		{name: "the text of the replaced release", files: []string{newVideo}, removed: true},
		{name: "a video that is there", files: []string{newVideo, oldVideo}},
		{name: "a video that a download manager moved aside", files: []string{newVideo, oldVideo + ".backup~"}},
		{name: "a title with no video left", files: []string{"movie.nfo"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := outputsTree(t, upgradedFilm, append(test.files, oldTextFile, oldText)...)

			removed, err := newVolumeWriter("movies-walk").removeOrphanDialogue(root, libraryKindMovies, upgradedFilm, oldText)

			if err != nil {
				t.Fatal(err)
			}
			if removed != test.removed || exists(filepath.Join(root, upgradedFilm, oldTextFile)) == test.removed {
				t.Errorf("removed = %v, want %v", removed, test.removed)
			}
			if !exists(filepath.Join(root, upgradedFilm, oldText)) {
				t.Error("the door removed the subtitle file beside the media")
			}
		})
	}
}

func TestTheDialogueDoorRefusesAnEntryThatIsNoExtractedText(t *testing.T) {
	for _, entry := range []string{"/etc/x.en.srt", "../Other (1999)/x.en.srt", "Extras/Deeper/x.en.srt", "x.srt", "x.en.yaml", ""} {
		t.Run(entry, func(t *testing.T) {
			root := outputsTree(t, upgradedFilm, newVideo)

			removed, err := newVolumeWriter("movies-walk").removeOrphanDialogue(root, libraryKindMovies, upgradedFilm, entry)

			if removed || err == nil {
				t.Errorf("removed = %v, err = %v, want a refusal", removed, err)
			}
		})
	}
}

// The ledger of a folder is a file that anything with the share can write, so
// a path in it never reaches a file that is not an extracted text.
func TestTheDialogueRemoveRefusesAPathOutsideItsDirectory(t *testing.T) {
	for _, text := range []string{oldText, ".liken/dialogue/../../" + oldText, ".liken/dialogue.yaml", "/etc/x.en.srt"} {
		t.Run(text, func(t *testing.T) {
			root := outputsTree(t, upgradedFilm, oldText, ".liken/dialogue.yaml")

			err := newVolumeWriter("movies-walk").removeDialogueText(filepath.Join(root, upgradedFilm), text)

			if err == nil || !exists(filepath.Join(root, upgradedFilm, oldText)) {
				t.Errorf("err = %v, want a refusal and the file kept", err)
			}
		})
	}
}

func TestTheDialogueRemoveKeepsASymbolicLink(t *testing.T) {
	root := outputsTree(t, upgradedFilm, newVideo, "elsewhere.srt", ".liken/dialogue/")
	folder := filepath.Join(root, upgradedFilm)
	if err := os.Symlink(filepath.Join(folder, "elsewhere.srt"), filepath.Join(folder, oldTextFile)); err != nil {
		t.Fatal(err)
	}

	err := newVolumeWriter("movies-walk").removeDialogueText(folder, oldTextFile)

	if err == nil || !exists(filepath.Join(folder, oldTextFile)) {
		t.Errorf("err = %v, want the link kept", err)
	}
}

func TestTheWalkNamesTheDialogueOfAGoneVideo(t *testing.T) {
	root := outputsTree(t, upgradedFilm, newVideo, oldTextFile, ".liken/dialogue/The Long Survey (1961) WEBDL-1080p.mkv.en.srt")
	scan := folderScan{root: root, library: "house/movies", kind: libraryKindMovies}

	swept := scan.sweepTitle(filepath.Join(root, upgradedFilm), time.Now())

	want := orphanOutput{Title: upgradedFilm, Entry: oldText, Kind: orphanDialogue}
	if len(swept.outputs) != 1 || swept.outputs[0] != want {
		t.Errorf("outputs = %v, want %v", swept.outputs, want)
	}
}
