package promote

// An archive in the outbox's own claim. The outbox's frames are at
// <Camera>/<Reservation>/<Target>/, and an archive.path and an
// archive.format can put an archived frame at a path of the same form.

import (
	"maps"
	"os"
	"path/filepath"
	"testing"
)

// sameClaim returns the options of a run whose archive is at path in the
// outbox's claim.
func (w *world) sameClaim(path string) Options {
	w.archive = w.outbox
	o := w.options()
	o.SameClaim, o.Path = true, path
	return o
}

func TestAnArchivedFrameOnTheSameClaimStaysInPlace(t *testing.T) {
	cases := []struct {
		name, path string
		// format is the frames' archive.format, up to the file's name.
		format string
	}{
		{"the archive has a directory of its own", "astro", "M42/m42/Luminance"},
		// A camera's frames are under its name, so only the catalog tells
		// an archived frame from a new one.
		{"the archive's directory has a camera's name", "east-main", "M42/m42/Luminance"},
		{"the archive is the root of the claim", "", "M42/Luminance/m42"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			options := w.sameClaim(c.path)
			first, second := lightFrame(frameID), lightFrame("0199d000-0000-7000-8000-000000000002")
			w.expose(c.format+"/one", first)
			if _, err := Run(options); err != nil {
				t.Fatalf("running the first promotion: %v", err)
			}
			w.expose(c.format+"/two", second)

			report, err := Run(options)

			if err != nil || report.Promoted != 1 || report.Left != 0 {
				t.Errorf("the second run returned %+v and %v, want 1 promoted frame, none left, and no error", report, err)
			}
			got := w.files(w.outbox)
			delete(got, filepath.Join(c.path, "catalog", "m42.jsonl"))
			want := map[string]string{
				filepath.Join(c.path, c.format, "one.fits"): string(first),
				filepath.Join(c.path, c.format, "two.fits"): string(second),
			}
			if !maps.Equal(got, want) {
				t.Errorf("the claim holds the frames %q, want %q", keys(got), keys(want))
			}
		})
	}
}

// Two targets of one object can share a claim, and their archived frames
// can be under a directory with the other target's name. The Job of m42
// must leave the frames of m42-ha where the catalog of m42-ha records
// them.
func TestAnotherTargetsArchivedFrameStaysInPlace(t *testing.T) {
	cases := []struct {
		name, path, otherPath, format string
	}{
		{"in a directory of the archive's own", "astro", "astro", "M42/m42/Ha"},
		{"in a directory with a camera's name", "east-main", "east-main", "M42/m42/Ha"},
		{"in the root of the claim", "", "", "M42/Ha/m42"},
		{"in another archive of the claim", "", "narrowband", "M42/m42/Ha"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			other := w.sameClaim(c.otherPath)
			other.Target = "m42-ha"
			w.write(filepath.Join(w.outbox, "east-main", "east-tonight", "m42-ha", c.format, "one.fits"), lightFrame(frameID))
			if report, err := Run(other); err != nil || report.Promoted != 1 {
				t.Fatalf("the Job of m42-ha returned %+v and %v, want 1 promoted frame and no error", report, err)
			}
			before := w.files(w.outbox)

			report, err := Run(w.sameClaim(c.path))

			if err != nil || report.Promoted != 0 {
				t.Errorf("the Job of m42 returned %+v and %v, want no promoted frame and no error", report, err)
			}
			if after := w.files(w.outbox); !maps.Equal(after, before) {
				t.Errorf("the claim holds %q, want it unchanged with %q", keys(after), keys(before))
			}
		})
	}
}

// A Job that works from another outbox puts a frame in the archive
// before it appends the frame's line, so only the directory shows that
// the frame is archived. When a Camera with the directory's name was
// deleted, the file can also be a new frame. The report lists the file
// in both cases, so the outbox still counts it.
func TestAFrameWithNoLineInTheArchivesDirectoryWaits(t *testing.T) {
	cases := []struct{ name, path, file string }{
		{"an archived frame", "astro", "astro/M42/m42/Ha/one.fits"},
		{"a new frame of a Camera that was deleted", "west-main", "west-main/west-tonight/m42/one.fits"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			options := w.sameClaim(c.path)
			w.write(filepath.Join(w.outbox, c.file), lightFrame(frameID))

			report, err := Run(options)

			if err != nil || report.Promoted != 0 || report.Left != 1 || len(report.Waiting) != 1 || report.Waiting[0].File != c.file {
				t.Errorf("Run returned %+v and %v, want no promoted frame, 1 left, %s waiting, and no error", report, err, c.file)
			}
			if got := keys(w.files(w.outbox)); len(got) != 1 || got[0] != c.file {
				t.Errorf("the claim holds %q, want only %s", got, c.file)
			}
		})
	}
}

// A Job that cannot read a catalog of the claim cannot tell which files
// are archived, so it moves none.
func TestAnotherTargetsUnreadableCatalogStopsTheRun(t *testing.T) {
	w := newWorld(t)
	options := w.sameClaim("")
	rel := w.expose("one", lightFrame(frameID))
	if err := os.MkdirAll(filepath.Join(w.outbox, "catalog", "m42-ha.jsonl"), 0o755); err != nil {
		t.Fatalf("making the catalog path a directory: %v", err)
	}

	report, err := Run(options)

	if err == nil || report.Promoted != 0 {
		t.Errorf("Run returned %+v and %v, want no promoted frame and an error", report, err)
	}
	if _, err := os.Stat(filepath.Join(w.outbox, rel)); err != nil {
		t.Errorf("the frame is not in the outbox, want it left there: %v", err)
	}
}
