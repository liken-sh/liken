package chordear

import (
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	inC, inD, inE, inF, inG, inA = 0, 2, 4, 5, 7, 9

	minor = 12
)

// strummed plays each chord on six strings for four beats at 120 bpm, once a beat, with a bass.
// It starts again from the first one until the time is over.
func strummed(seconds float64, chords ...int) []float32 {
	b := newBand(7)
	out := make([]float64, int(seconds*earRate))
	for beat := range int(seconds * 2) {
		chord := chords[beat/4%len(chords)]
		steps := []int{0, 4 - chord/12, 7}
		for i, note := range b.keys(chord%12, steps) {
			add(out, b.pluck(float64(note), earRate, 0.997, 0.5), beat*earRate/2+i*60, 1)
		}
		add(out, b.pluck(float64(deep(chord%12)), earRate/2, 0.997, 0.4), beat*earRate/2, 1.5)
	}
	return b.mix(out, make([]float64, len(out)), make([]float64, len(out)), make([]float64, len(out)))
}

func listens(t *testing.T, rate int) *Ear {
	t.Helper()
	ear, err := New(rate)
	if err != nil {
		t.Fatal(err)
	}
	return ear
}

func (e *Ear) state(back time.Duration) State {
	var s State
	e.At(e.Heard()-back, &s)
	return s
}

func written(of []Heard) string {
	var out []string
	for _, each := range of {
		out = append(out, each.Chord.Name())
	}
	return strings.Join(out, " ")
}

func TestItNamesTheChordsOfASong(t *testing.T) {
	ear := listens(t, earRate)
	ear.Hear(strummed(16, inC, inA+minor, inF, inG))
	s := ear.state(0)
	if got, want := written(s.Past)+" "+s.Now.Chord.Name(), "C Am F G C Am F G"; got != want {
		t.Errorf("heard %s, want %s", got, want)
	}
	for i, heard := range s.Past {
		if want := time.Duration(i) * 2 * time.Second; (heard.From - want).Abs() > 300*time.Millisecond {
			t.Errorf("%s began at %v, want about %v", heard.Chord.Name(), heard.From, want)
		}
		if !heard.Sure {
			t.Errorf("%s isn't sure", heard.Chord.Name())
		}
	}
}

func TestItKnowsWhatComesNextWhenSomebodyHearsTheSoundLater(t *testing.T) {
	ear := listens(t, earRate)
	ear.Hear(strummed(9, inC, inG, inD, inE+minor))
	s := ear.state(6 * time.Second)
	if s.Now.Chord.Name() != "G" || !s.HasNext || s.Next.Chord.Name() != "D" || !s.Next.Sure {
		t.Errorf("now %s and next %s (%v, sure %v), want G and D", s.Now.Chord.Name(), s.Next.Chord.Name(), s.HasNext, s.Next.Sure)
	}
	if (s.Next.From - 4*time.Second).Abs() > 300*time.Millisecond {
		t.Errorf("D comes at %v, want about 4 s", s.Next.From)
	}
}

func TestItPredictsAChordFromTheLastTimes(t *testing.T) {
	ear := listens(t, earRate)
	ear.Hear(strummed(41, inC, inA+minor, inF, inG))
	s := ear.state(0)
	if s.Now.Chord.Name() != "C" || s.Next.Chord.Name() != "Am" || !s.Next.Sure {
		t.Errorf("now %s and next %s (sure %v), want C and Am", s.Now.Chord.Name(), s.Next.Chord.Name(), s.Next.Sure)
	}
	if (s.Next.From - 42*time.Second).Abs() > 300*time.Millisecond {
		t.Errorf("Am comes at %v, want about 42 s", s.Next.From)
	}
}

func TestAFirstTimeIsNeverSureOfWhatComesNext(t *testing.T) {
	ear := listens(t, earRate)
	ear.Hear(strummed(7, inC, inA+minor, inF, inG))
	if s := ear.state(0); !s.HasNext || s.Next.Sure {
		t.Errorf("next %s (%v, sure %v), want a guess that isn't sure", s.Next.Chord.Name(), s.HasNext, s.Next.Sure)
	}
}

func TestAChordOfAClockComesOnABeat(t *testing.T) {
	ear := listens(t, earRate)
	sound := strummed(41, inC, inA+minor, inF, inG)
	for beat := range 82 {
		ear.Beat(Beat{At: time.Duration(beat) * 500 * time.Millisecond, Place: beat % 4, Meter: 4})
		ear.Hear(sound[beat*earRate/2 : (beat+1)*earRate/2])
	}
	s := ear.state(0)
	if s.Beat != 500*time.Millisecond || s.Next.From != 42*time.Second || s.Next.Chord.Name() != "Am" {
		t.Errorf("a beat of %v, and %s at %v, want 500ms, and Am at 42s", s.Beat, s.Next.Chord.Name(), s.Next.From)
	}
	ear.ClockStopped()
	if s := ear.state(0); s.Beat != 0 {
		t.Errorf("a beat of %v without a clock, want none", s.Beat)
	}
}

func TestSilenceHasNoChord(t *testing.T) {
	ear := listens(t, earRate)
	ear.Hear(strummed(4, inC, inG))
	ear.Hear(make([]float32, 3*earRate))
	if s := ear.state(0); s.Sounds || s.HasNext {
		t.Errorf("silence is %s, want no chord", s.Now.Chord.Name())
	}
}

func TestNoiseIsNeverASureChord(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	noise := make([]float32, 8*earRate)
	for i := range noise {
		noise[i] = float32(random.NormFloat64() * 0.1)
	}
	ear := listens(t, earRate)
	ear.Hear(noise)
	if s := ear.state(0); s.Now.Sure {
		t.Errorf("noise is %s for sure", s.Now.Chord.Name())
	}
}

func TestItHearsMusicThatIsOutOfTune(t *testing.T) {
	sound := strummed(12, inC, inA+minor, inF, inG)
	// A record that turns 2% too slowly is a third of a semitone low.
	slow := make([]float32, len(sound))
	for i := range slow {
		at := float64(i) * 0.98
		whole := int(at)
		slow[i] = sound[whole] + float32(at-float64(whole))*(sound[min(whole+1, len(sound)-1)]-sound[whole])
	}
	ear := listens(t, earRate)
	ear.Hear(slow)
	s := ear.state(0)
	if got := written(s.Past[max(0, len(s.Past)-4):]); !strings.Contains("C Am F G C Am F G", got) {
		t.Errorf("heard %s, want a part of C Am F G", got)
	}
}

func TestARestartForgetsEverything(t *testing.T) {
	sound := strummed(9, inE+minor, inC, inG, inD)
	fresh, used := listens(t, earRate), listens(t, earRate)
	used.Beat(Beat{Meter: 4})
	used.Hear(strummed(11, inC, inF))
	used.Restart()
	fresh.Hear(sound)
	used.Hear(sound)
	a, b := fresh.state(0), used.state(0)
	if a.Now != b.Now || a.Next != b.Next || !slices.Equal(a.Past, b.Past) || a.Beat != b.Beat {
		t.Errorf("after a restart %s | %+v, want %s | %+v", written(b.Past), b.Now, written(a.Past), a.Now)
	}
}

func TestTheSizeOfABlockChangesNothing(t *testing.T) {
	sound := strummed(6, inC, inG)
	whole, parts := listens(t, earRate), listens(t, earRate)
	whole.Hear(sound)
	for part := range slices.Chunk(sound, 317) {
		parts.Hear(part)
	}
	if a, b := whole.state(0), parts.state(0); a.Now != b.Now || !slices.Equal(a.Past, b.Past) {
		t.Errorf("%+v in one block and %+v in many", a.Now, b.Now)
	}
}

func TestNothingIsGarbage(t *testing.T) {
	ear := listens(t, 48000)
	block := make([]float32, 4800)
	for i := range block {
		block[i] = float32(math.Sin(float64(i) * 2 * math.Pi * 220 / 48000))
	}
	var s State
	found := testing.AllocsPerRun(30, func() {
		ear.Beat(Beat{At: ear.Heard(), Meter: 4})
		ear.Hear(block)
		ear.At(ear.Heard(), &s)
	})
	if found > 0 {
		t.Errorf("%v allocations for each tenth of a second, want none", found)
	}
}

func TestItTakesTheRatesOfSoundCards(t *testing.T) {
	for _, rate := range []int{8000, 16000, 44100, 48000, 96000} {
		ear := listens(t, rate)
		sound := make([]float32, 2*rate)
		for i := range sound {
			for _, note := range []float64{45, 57, 60, 64} { // A minor
				angle := float64(i) * 2 * math.Pi * hertz(note) / float64(rate)
				sound[i] += float32(0.1*math.Sin(angle) + 0.02*math.Sin(2*angle))
			}
		}
		ear.Hear(sound)
		if s := ear.state(0); s.Now.Chord.Name() != "Am" || ear.Heard() != 2*time.Second {
			t.Errorf("at %d samples a second it's %s after %v, want Am after 2s", rate, s.Now.Chord.Name(), ear.Heard())
		}
	}
}

func TestItRefusesARateThatNoSoundCardHas(t *testing.T) {
	for _, rate := range []int{0, 7999, 192001} {
		if _, err := New(rate); err == nil {
			t.Errorf("%d samples a second work, want an error", rate)
		}
	}
}
