package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// withChords is a song of two guitars and a bass whose first layer plays 2 seconds of each
// chord. A question mark has no name.
func withChords(names string, changes ...func(*recording.Song)) recording.Song {
	song := withChorus("guitar", "guitar 2", "bass")
	found := func(take, names string) recording.TakeChords {
		entry := recording.TakeChords{Take: take, Inputs: []string{map[string]string{"t1": "guitar", "t3": "bass"}[take]}}
		for index, name := range strings.Fields(names) {
			entry.Chords = append(entry.Chords, recording.TakeChord{Name: strings.Trim(name, "?"), From: int64(index) * 2 * songRate, Frames: 2 * songRate})
		}
		return entry
	}
	song.Status.Chords = []recording.TakeChords{found("t1", names), found("t3", "E A")}
	for _, change := range changes {
		change(&song)
	}
	return song
}

// chordsOnThePage has the rows that say that the chords come from them, and the chords.
func chordsOnThePage(page *picturedPage) string {
	var words []string
	for _, row := range page.Rows {
		if slices.Contains(row.Print, "chords") {
			words = append(words, row.Name+":")
		}
	}
	for _, chord := range page.Chart.Chords {
		words = append(words, fmt.Sprintf("%s@%g-%g", chord.Name, chord.At, chord.To))
	}
	return strings.Join(words, " ")
}

func TestTheChordsOfASongAreAtItsTimeline(t *testing.T) {
	t.Parallel()
	without := func(take string) func(*recording.Song) {
		return func(s *recording.Song) {
			s.Status.Chords = slices.DeleteFunc(s.Status.Chords, func(c recording.TakeChords) bool { return c.Take == take })
		}
	}
	for name, test := range map[string]struct {
		song    recording.Song
		tracks  string
		hearing string
		want    string
	}{
		"the first layer":                         {withChords("Am F"), "guitar bass", "", "guitar: Am@0-2 F@2-4"},
		"a name that isn't sure":                  {withChords("Am ? F"), "guitar bass", "", "guitar: Am@0-2 @2-4 F@4-6"},
		"the inputs have only the bass":           {withChords("Am F"), "bass", "", "bass: E@0-2 A@2-4"},
		"no input":                                {withChords("Am F"), "", "", ""},
		"no name in the first layer":              {withChords("? ?"), "guitar bass", "", "bass: E@0-2 A@2-4"},
		"a take from before the finder":           {withChords("Am", without("t1")), "guitar bass", "", "bass: E@0-2 A@2-4"},
		"a take that the finder is still hearing": {withChords("Am", without("t1")), "guitar bass", "t1", ""},
		"a muted layer":                           {withChords("Am F", func(s *recording.Song) { s.Spec.Layers[0].Muted = true }), "guitar", "", "guitar: Am@0-2 F@2-4"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := opened(t, test.song)
			e.f.chordTracks, e.f.hearing = map[string]bool{}, map[string]bool{test.hearing: true}
			for _, track := range strings.Fields(test.tracks) {
				e.f.chordTracks[track] = true
			}
			page, _ := e.p.draw(e.f)
			if got := chordsOnThePage(page); got != test.want {
				t.Errorf("the page has %q, want %q", got, test.want)
			}
		})
	}
}

// writeTracks saves what the recorder of a room will have in its outbox after the next take: silence
// until now, and then 20 seconds of a sound. Its calculation is most of the time that the test needs.
func (r *layeredRoom) writeTracks(t *testing.T, outbox string, sound func(float64) float64) {
	t.Helper()
	s := &archivedSession{root: t.TempDir(), rate: 48000, frames: r.frame() + 60*48000}
	if err := os.MkdirAll(s.path(""), 0o755); err != nil {
		t.Fatal(err)
	}
	now := float64(r.frame()) / float64(s.rate)
	s.track(t, "vocal", func(seconds float64) float64 {
		if seconds < now || seconds > now+20 {
			return 0
		}
		return sound(seconds)
	})
	if err := os.Rename(s.path(""), filepath.Join(outbox, r.uid)); err != nil {
		t.Fatal(err)
	}
}

// The whole way: a take ends, the finder of the operator's pod reads its files, control writes
// the chords, and they are on the page.
func TestATakeGetsItsChords(t *testing.T) {
	if testing.Short() {
		t.Skip("computes for a minute under the race detector")
	}
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		outbox := t.TempDir()
		r := newLayeredRoom(t, func(w *world) {
			w.applyTunerAccess(t)
			w.cluster.tuners.outbox = outbox
			w.api.put(recordersKind, practice(layering, findingChords("vocal")))
		})
		r.key("enter")
		r.goOn(second)
		r.takeOf(t, "space", 6*second, "kick")
		r.goOn(5 * second)
		r.writeTracks(t, outbox, unevenPiano)
		r.takeOf(t, "space", 14*second, "vocal")
		r.goOn(10 * second)
		songs := r.songs(t)
		if len(songs) != 1 || len(songs[0].Status.Chords) != 1 || len(songs[0].Status.Chords[0].Chords) < 3 {
			t.Fatalf("the Songs are %+v, want the chords of the vocal in one", songs)
		}
		page := r.picture(t).Page
		if got := chordsOnThePage(page); !strings.HasPrefix(got, "vocal: ") || len(page.Chart.Chords) != len(songs[0].Status.Chords[0].Chords) {
			t.Errorf("the page has %q, want the chords of the vocal", got)
		}
		if got := len(page.Chart.Chords); got > 6 {
			t.Errorf("there are %d chords in 14 seconds", got)
		}
	})
}
