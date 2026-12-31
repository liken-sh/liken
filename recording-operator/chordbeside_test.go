package main

// The chord in the tuner's place.

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// besideStep is what the finder and the tuner say from now on, and for how long. A name with
// "?" isn't sure, and the note 0 is none.
type besideStep struct {
	chord string
	note  int
	lasts time.Duration
	// strum means that the note is the common pitch of a chord.
	strum bool
}

// saying and strumming are steps with one string and with several.
func saying(chord string, note int, lasts time.Duration) besideStep {
	return besideStep{chord, note, lasts, false}
}

func strumming(chord string, pitch int, lasts time.Duration) besideStep {
	return besideStep{chord, pitch, lasts, true}
}

// placed plays the steps in lines of 50 ms, and says what the place had: each thing once, with
// the tenths of a second that it was there.
func placed(steps ...besideStep) string {
	const line = 50 * time.Millisecond
	var place tunersPlace
	var shown []string
	now, chord, from := time.Unix(1000, 0), "", time.Time{}
	for _, step := range steps {
		if step.chord != chord {
			chord, from = step.chord, now
		}
		if chord == "" {
			from = time.Time{}
		}
		for end := now.Add(step.lasts); now.Before(end); now = now.Add(line) {
			heard := songChords{now: chord, from: from}
			if chord == "" || strings.HasSuffix(chord, "?") {
				heard.now = ""
			}
			what := "-"
			name, over, isNote := place.look(now, heard, step.note, step.strum)
			switch {
			case over:
				what = "(" + name + ")"
			case name != "":
				what = name
			case isNote:
				what = "note"
			}
			if len(shown) == 0 || shown[len(shown)-1] != what {
				shown = append(shown, what)
			}
		}
	}
	return strings.Join(shown, " ")
}

func TestTheTunersPlaceHasANoteOrAChord(t *testing.T) {
	t.Parallel()
	const second = time.Second
	for name, c := range map[string]struct {
		steps []besideStep
		want  string
	}{
		"nothing":                          {[]besideStep{saying("", 0, second)}, "-"},
		"a note":                           {[]besideStep{saying("", 57, second), saying("", 0, second)}, "note -"},
		"a chord":                          {[]besideStep{saying("Am", 0, 2*second), saying("", 0, 2*second)}, "- Am (Am) -"},
		"four chords after each other":     {[]besideStep{saying("Am", 0, second), saying("?", 0, second/2), saying("F", 0, second), saying("C", 0, second)}, "- Am F C"},
		"a name for a moment":              {[]besideStep{saying("Am", 0, second/20), saying("?", 0, second)}, "-"},
		"something without a name goes on": {[]besideStep{saying("Am", 0, second), saying("?", 0, 3*second)}, "- Am (Am) -"},
		"a chord gets its third":           {[]besideStep{saying("A5", 0, second), saying("Am", 0, second)}, "- A5 Am"},
		"the common pitch of a strum before its name":        {[]besideStep{strumming("", 33, second/2), strumming("Am", 33, second)}, "- Am"},
		"a strum that gets no name":                          {[]besideStep{strumming("", 33, 2*second)}, "- note"},
		"another strum before its name":                      {[]besideStep{saying("Am", 0, second), strumming("?", 29, second/2), strumming("F", 29, second)}, "- Am F"},
		"the first string of a strum":                        {[]besideStep{saying("Am", 0, second), saying("Am", 41, second/10), strumming("?", 29, second/2)}, "- Am"},
		"somebody turns a peg, and the finder hears a chord": {[]besideStep{saying("", 40, second), saying("A5", 40, 3*second)}, "note"},
		"the note goes away for a moment":                    {[]besideStep{saying("", 40, second), saying("A5", 0, second/5), saying("A5", 40, second)}, "note - note"},
		"a string after a chord, which still has its name":   {[]besideStep{saying("Am", 0, second), saying("Am", 45, 2*second)}, "- Am note"},
		"a note after a chord that is over":                  {[]besideStep{saying("Am", 0, second), saying("", 0, second/4), saying("", 57, second)}, "- Am (Am) note"},
		"a chord after a note":                               {[]besideStep{saying("", 57, second), saying("", 0, second/2), saying("C", 0, second)}, "note - C"},
		"between two notes":                                  {[]besideStep{saying("E", 40, second), saying("E", 0, second/10), saying("E", 45, second)}, "note - note"},
		"a melody":                                           {[]besideStep{saying("", 57, second/4), saying("", 59, second/4), saying("", 60, second/4)}, "note"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := placed(c.steps...); got != c.want {
				t.Errorf("the place has %q, want %q", got, c.want)
			}
		})
	}
}

// placeOf says what a track of the last line has in the tuner's place.
func (r *room) placeOf(t *testing.T, track string) string {
	t.Helper()
	for _, each := range r.picture(t).Tracks {
		switch {
		case each.Name != track:
		case each.Chord != nil && each.Pitch != nil:
			t.Errorf("%s has the chord %s and a pitch", track, each.Chord.Name)
		case each.Chord != nil:
			return each.Chord.Name
		case each.Pitch != nil:
			return "note"
		}
	}
	return ""
}

// strum is C major on four strings, whose common pitch is far below them.
var strum = &tone{hertz: 65.4, level: -20, several: true, at: func(seconds float64) float64 {
	sum := 0.0
	for _, note := range []float64{130.8, 164.8, 196, 261.6} {
		sum += sine(note, -26).at(seconds) + sine(2*note, -32).at(seconds)
	}
	return sum
}}

// A keyboard on one channel and no song to play along to: the tuner and the real chord
// finder hear it.
func TestTheChordsOfAChannelWithoutPlayAlong(t *testing.T) {
	t.Parallel()
	const synthLeft = 7
	wired := func(w *world) {
		w.api.put(studiosKind, practiceRoom(func(s *studio.Studio) {
			s.Spec.Sources[0].Channels = append(s.Spec.Sources[0].Channels, studio.Channel{Number: synthLeft, Name: "synth-left"})
		}))
	}
	for name, c := range map[string]struct {
		tuner       []string
		line, place string
	}{
		"the tuner hears it too":     {nil, "synth-left >C", "C"},
		"the tuner has other inputs": {[]string{"vocal"}, "synth-left >C", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				r := newTunedRoom(t, func(a *fakeAudio) { a.played[synthLeft] = strum }, wired, func(w *world) {
					w.api.put(recordersKind, practice(tuning, findingChords("synth-left"), func(r *recording.Recorder) {
						r.Spec.Tuner.Inputs, r.Spec.Channels = c.tuner, recording.Channels{}
					}))
				})
				wait(5 * second)
				if spec := r.recorder(t).Spec; spec.PlayAlong != nil {
					t.Fatal("somebody plays along")
				}
				drawn := r.picture(t)
				if drawn.Page == nil || drawn.Page.Loop == nil {
					t.Fatalf("the line is %s, want the chords of the channel", r.line(t))
				}
				loop := drawn.Page.Loop
				if got := loop.Name + " " + strings.Split(loopLine(loop), "|")[pastOnLine]; got != c.line {
					t.Errorf("the line of chords is %q, want %q", got, c.line)
				}
				if got := r.placeOf(t, "synth-left"); got != c.place {
					t.Errorf("the tuner's place has %q, want %q", got, c.place)
				}
			})
		})
	}
}

// A finder that is gone knows nothing about now, and the tuner goes on without it.
func TestTheTunersPlaceWithoutAFinder(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newTunedRoom(t, func(a *fakeAudio) { a.played[vocal] = strum }, func(w *world) {
			w.api.put(recordersKind, practice(tuning, findingChords("vocal")))
		})
		wait(5 * second)
		if got := r.placeOf(t, "vocal"); got != "C" {
			t.Fatalf("the place has %q, want C", got)
		}
		r.api.edit(recordersKind, practiceKey, func(o object) { o["spec"].(object)["chords"] = nil })
		wait(chordContact + 2*chordLeaves)
		r.audio.plays(vocal, sine(220, -20))
		wait(second)
		if got := r.placeOf(t, "vocal"); got != "note" {
			t.Errorf("the place has %q, want the note of the tuner", got)
		}
	})
}
