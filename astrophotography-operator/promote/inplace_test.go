package promote

// Runs in which a frame's archived file and its outbox file can be one
// file. A Job that deleted the outbox file there would delete the frame.

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// ownDir is the target's directory of the outbox.
var ownDir = filepath.Join("east-main", "east-tonight", "m42")

// mountAgain returns a second path to a directory. It is a symbolic
// link, because a test cannot make a bind mount without root. In both
// cases the two paths lead to one directory.
func (w *world) mountAgain(dir string) string {
	w.t.Helper()
	again := filepath.Join(w.t.TempDir(), "again")
	if err := os.Symlink(dir, again); err != nil {
		w.t.Fatalf("linking %s to %s: %v", again, dir, err)
	}
	return again
}

func TestAFrameWhoseArchivedPathIsItsOwnIsRecordedAndKept(t *testing.T) {
	layouts := []struct {
		name    string
		options func(w *world) Options
	}{
		{"on the same claim", func(w *world) Options { return w.sameClaim(ownDir) }},
		{"on another mount of the claim", func(w *world) Options {
			o := w.sameClaim(ownDir)
			o.SameClaim, o.Archive = false, w.mountAgain(w.outbox)
			return o
		}},
		{"on a mount of the target's directory", func(w *world) Options {
			o := w.sameClaim("")
			o.SameClaim, o.Archive = false, w.mountAgain(filepath.Join(w.outbox, ownDir))
			return o
		}},
		{"with a second hard link that a person made", func(w *world) Options {
			if err := os.Link(filepath.Join(w.outbox, ownDir, "one.fits"), filepath.Join(w.t.TempDir(), "mine.fits")); err != nil {
				w.t.Fatalf("linking the frame: %v", err)
			}
			return w.sameClaim(ownDir)
		}},
	}
	states := []struct {
		name string
		// earlier is what a run that was killed did.
		earlier  func(w *world, o Options) error
		want     error
		promoted int32
	}{
		{"with no earlier run", func(*world, Options) error { return nil }, nil, 1},
		{"after a crash during the append", func(w *world, _ Options) error {
			w.write(filepath.Join(w.outbox, ownDir, "catalog", "m42.jsonl"), []byte(`{"record":"frame","fra`))
			return nil
		}, nil, 1},
		{"after a crash that followed the append", func(_ *world, o Options) error {
			_, err := Run(crashAt(o, stepRecorded))
			return err
		}, errCrash, 0},
		{"after a whole run", func(_ *world, o Options) error {
			_, err := Run(o)
			return err
		}, nil, 0},
	}
	for _, layout := range layouts {
		for _, state := range states {
			t.Run(layout.name+" "+state.name, func(t *testing.T) {
				w := newWorld(t)
				frame := lightFrame(frameID)
				w.expose("one", frame)
				options := layout.options(w)
				if err := state.earlier(w, options); !errors.Is(err, state.want) {
					t.Fatalf("the earlier run returned %v, want %v", err, state.want)
				}

				report, err := Run(options)

				if err != nil || report.Promoted != state.promoted || report.Left != 0 || len(report.Totals) != 1 || report.Totals[0].Frames != 1 {
					t.Errorf("Run returned %+v and %v, want %d promoted, none left, 1 frame in the totals, and no error", report, err, state.promoted)
				}
				got := w.files(filepath.Join(w.outbox, ownDir))
				delete(got, filepath.Join("catalog", "m42.jsonl"))
				if want := map[string]string{"one.fits": string(frame)}; !maps.Equal(got, want) {
					t.Errorf("the target's directory holds the frames %q, want one.fits", keys(got))
				}
			})
		}
	}
}

// linkThenUnlink gives the frame its archived name before it removes the
// outbox name, so a crash between the two leaves one file with two names.
// The outbox name can go, because the archived name keeps the file.
func TestARerunRemovesTheOutboxNameThatALinkLeft(t *testing.T) {
	w := newWorld(t)
	options := w.sameClaim("astro")
	frame := lightFrame(frameID)
	rel := w.expose("one", frame)
	if _, err := Run(crashAt(options, stepRecorded)); !errors.Is(err, errCrash) {
		t.Fatalf("the first run returned %v, want the crash", err)
	}
	if err := os.Link(filepath.Join(w.outbox, rel), filepath.Join(w.outbox, "astro", "one.fits")); err != nil {
		t.Fatalf("linking the archived name: %v", err)
	}

	report, err := Run(options)

	if err != nil || report.Promoted != 1 {
		t.Errorf("Run returned %+v and %v, want 1 promoted frame and no error", report, err)
	}
	if got := withoutCatalog(w.files(w.outbox)); !maps.Equal(got, map[string]string{"astro/one.fits": string(frame)}) {
		t.Errorf("the claim holds the frames %q, want only astro/one.fits", keys(got))
	}
}

// onDevice is a file as another mount of its share reports it: the same
// inode number, size, and time, and another device number.
type onDevice struct {
	fs.FileInfo
	device uint64
}

func (o onDevice) Sys() any {
	stat := *o.FileInfo.Sys().(*syscall.Stat_t)
	stat.Dev = o.device
	return &stat
}

func TestAFileOnTwoMountsOfAShareIsOneFile(t *testing.T) {
	w := newWorld(t)
	w.write(filepath.Join(w.outbox, "one"), []byte("frame"))
	w.write(filepath.Join(w.outbox, "two"), []byte("frame"))
	one, errOne := os.Stat(filepath.Join(w.outbox, "one"))
	two, errTwo := os.Stat(filepath.Join(w.outbox, "two"))
	if err := errors.Join(errOne, errTwo); err != nil {
		t.Fatalf("reading the files: %v", err)
	}
	if !oneFile(one, onDevice{one, 1 << 40}) {
		t.Error("a file and the same file on another mount are two files, want one")
	}
	if oneFile(one, two) {
		t.Error("a file and its copy are one file, want two")
	}
}

// The archived file can go between the hash and the delete, for example
// when a person moves it. The outbox then has the only copy.
func TestAFrameStaysWhenItsArchivedFileIsGoneBeforeTheDelete(t *testing.T) {
	w := newWorld(t)
	rel := w.expose("one", lightFrame(frameID))
	options := w.options()
	options.after = func(step, _ string) error {
		if step == stepRecorded {
			return os.Remove(filepath.Join(w.archive, "astro", "one.fits"))
		}
		return nil
	}

	report, err := Run(options)

	if err != nil || report.Promoted != 0 || len(report.Failures) != 1 || report.Failures[0].Reason != ReasonCopyFailed {
		t.Errorf("Run returned %+v and %v, want no promoted frame, 1 failure with the reason %s, and no error", report, err, ReasonCopyFailed)
	}
	if _, err := os.Stat(filepath.Join(w.outbox, rel)); err != nil {
		t.Errorf("the frame is not in the outbox, want it kept: %v", err)
	}
}
