package subtitletracks_test

// damage_test.go reads files that are cut short, or that hold one wrong byte,
// at every place of the file. A size or an offset the file states is the
// dangerous part of one, and each of them is a few bytes, so one wrong byte at
// every place reaches all of them.

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/liken-sh/liken/library-operator/subtitletracks"
	build "github.com/liken-sh/liken/library-operator/subtitletracks/subtitletrackstest"
)

// The shapes of file that the damage goes into.
var wholeFiles = map[string][]byte{
	"cues last":     build.Matroska{Tracks: []build.Track{{Lines: spoken, Name: "English"}, {Codec: "S_TEXT/ASS", Lines: spoken}}}.Bytes(),
	"cues first":    build.Matroska{Tracks: []build.Track{{Lines: spoken, LanguageBCP47: "en-US"}}, CuesFirst: true, Simple: true}.Bytes(),
	"compressed":    build.Matroska{Tracks: []build.Track{{Lines: spoken, Compress: true}}}.Bytes(),
	"stripped":      build.Matroska{Tracks: []build.Track{{Lines: spoken, Stripped: "T"}}}.Bytes(),
	"mp4":           build.MP4{Tracks: []build.Track{{Lines: spoken, Language: "eng"}}, Delay: 400}.Bytes(),
	"mp4 with wide": build.MP4{Tracks: []build.Track{{Lines: spoken}}, Wide: true}.Bytes(),
}

// readAll opens a file and reads every track. The error is the first one.
func readAll(t *testing.T, file io.ReaderAt, size int) error {
	t.Helper()
	held, err := subtitletracks.Open(t.Context(), file, int64(size))
	if err != nil {
		return err
	}
	for _, track := range held.Tracks {
		if _, cuesErr := held.Cues(t.Context(), track, 1); cuesErr != nil && err == nil {
			err = cuesErr
		}
	}
	return err
}

// Whether a file with this error is one the caller records as a miss, or one
// that reads.
func isMissOrNone(err error) bool {
	return err == nil || errors.Is(err, subtitletracks.ErrFormat) || errors.Is(err, subtitletracks.ErrNoIndex)
}

func TestAFileCutShortIsAMiss(t *testing.T) {
	for name, whole := range wholeFiles {
		t.Run(name, func(t *testing.T) {
			for length := range whole {
				if err := readAll(t, bytes.NewReader(whole[:length]), length); !isMissOrNone(err) {
					t.Fatalf("the first %d of %d bytes: %v, want a miss", length, len(whole), err)
				}
			}
		})
	}
}

// A file still being copied has its whole size and an end of zeros.
func TestAFileThatEndsBeforeItsSizeIsAMiss(t *testing.T) {
	for name, whole := range wholeFiles {
		t.Run(name, func(t *testing.T) {
			for length := range whole {
				if err := readAll(t, bytes.NewReader(whole[:length]), len(whole)); !isMissOrNone(err) {
					t.Fatalf("%d bytes of a file of %d: %v, want a miss", length, len(whole), err)
				}
			}
		})
	}
}

// The byte that the builder fills its blocks of video with. The reader never
// reads one.
const videoByte = 0xAB

func TestOneWrongByteIsAtMostAMiss(t *testing.T) {
	for name, whole := range wholeFiles {
		t.Run(name, func(t *testing.T) {
			for at, right := range whole {
				if right == videoByte {
					continue
				}
				for _, wrong := range []byte{0x00, 0xFF, right ^ 0x80} {
					damaged := bytes.Clone(whole)
					damaged[at] = wrong
					if err := readAll(t, bytes.NewReader(damaged), len(damaged)); !isMissOrNone(err) {
						t.Fatalf("byte %d as %#x: %v, want a miss", at, wrong, err)
					}
				}
			}
		})
	}
}

// failsAfter is a volume that answers a number of reads and then goes away.
type failsAfter struct {
	io.ReaderAt
	reads int
	err   error
}

func (f *failsAfter) ReadAt(data []byte, offset int64) (int, error) {
	if f.reads == 0 {
		return 0, f.err
	}
	f.reads--
	return f.ReaderAt.ReadAt(data, offset)
}

func TestAReadThatFailsAnywhereIsTheErrorOfTheVolume(t *testing.T) {
	refused := errors.New("the server went away")
	for name, whole := range wholeFiles {
		t.Run(name, func(t *testing.T) {
			failures := 0
			for reads := range 100 {
				volume := &failsAfter{ReaderAt: bytes.NewReader(whole), reads: reads, err: refused}
				held, err := subtitletracks.Open(t.Context(), volume, int64(len(whole)))
				if err == nil {
					_, err = held.Cues(t.Context(), held.Tracks[0], 1)
				}
				if err == nil {
					break
				}
				failures++
				if !errors.Is(err, refused) || errors.Is(err, subtitletracks.ErrFormat) {
					t.Fatalf("after %d reads: %v, want the volume's own", reads, err)
				}
			}
			if failures < 4 {
				t.Errorf("only %d reads failed, want each read of the file to fail once", failures)
			}
		})
	}
}
