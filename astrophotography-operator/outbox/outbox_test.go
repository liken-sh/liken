package outbox

import (
	"testing"
)

func TestFramePathUploadAndParseAgree(t *testing.T) {
	cases := []struct {
		name   string
		frame  Frame
		path   string
		dir    string
		prefix string
	}{
		{"a light frame in a directory of the format",
			Frame{Camera: "east-main", Reservation: "east-tonight", Target: "m42", Name: "M42/2026-10-12/Luminance/M42_Luminance_300s_20261012T231506Z_4f2a9c01d3e7"},
			"east-main/east-tonight/m42/M42/2026-10-12/Luminance/M42_Luminance_300s_20261012T231506Z_4f2a9c01d3e7.fits",
			"/outbox/east-main/east-tonight/m42/M42/2026-10-12/Luminance",
			"M42_Luminance_300s_20261012T231506Z_4f2a9c01d3e7"},
		{"a light frame at the top of the target's directory",
			Frame{Camera: "east-main", Reservation: "east-tonight", Target: "m42", Name: "M42_0001"},
			"east-main/east-tonight/m42/M42_0001.fits",
			"/outbox/east-main/east-tonight/m42",
			"M42_0001"},
		{"a centering frame",
			Frame{Camera: "east-main", Reservation: "east-tonight", Name: "0199d3a0-0000-7000-8000-000000000001"},
			"east-main/east-tonight/_centering/0199d3a0-0000-7000-8000-000000000001.fits",
			"/outbox/east-main/east-tonight/_centering",
			"0199d3a0-0000-7000-8000-000000000001"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir, prefix := c.frame.Upload()
			if got := c.frame.Path(); got != c.path {
				t.Errorf("Path = %q, want %q", got, c.path)
			}
			if dir != c.dir || prefix != c.prefix {
				t.Errorf("Upload = %q, %q; want %q, %q", dir, prefix, c.dir, c.prefix)
			}
			if parsed, err := Parse(c.path); err != nil || parsed != c.frame {
				t.Errorf("Parse(%q) = %+v, %v; want %+v, nil", c.path, parsed, err, c.frame)
			}
		})
	}
}

// The outbox pod reads paths by the same layout, in frames/src/layout.rs, and
// its tests read the same file.
func TestParseReadsThePathsThatTheOutboxPodReads(t *testing.T) {
	type path struct {
		Path, Camera, Reservation, Target, Name, Refused string
	}
	for _, c := range fromFile[[]path](t, "testdata/paths.json") {
		t.Run(c.Path, func(t *testing.T) {
			frame, err := Parse(c.Path)
			refused := ""
			if err != nil {
				refused = err.Error()
			}
			if want := (Frame{Camera: c.Camera, Reservation: c.Reservation, Target: c.Target, Name: c.Name}); frame != want || refused != c.Refused {
				t.Errorf("Parse = %+v, %q; want %+v, %q", frame, refused, want, c.Refused)
			}
		})
	}
}

func TestTargetGlobMatchesEveryCameraAndReservation(t *testing.T) {
	if got, want := TargetGlob("m42"), "/outbox/*/*/m42"; got != want {
		t.Errorf("TargetGlob = %q, want %q", got, want)
	}
}
