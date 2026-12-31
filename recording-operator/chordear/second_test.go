package chordear

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/liken-sh/liken/recording-operator/chordnet"
)

// knowingNet says which chord sounds in each second, whatever it hears, or nothing. So these tests are about
// what the Ear does with the answer, and chordnet has its own about a net.
type knowingNet struct {
	chords             []int
	arithmetic, weight float64
	sure               chordnet.Sure
	flat               bool // every chord is as likely as the others
	sounds             float64

	heard, end, answers, restarts int
	tuning                        float64
}

func (n *knowingNet) Tune(semitones float64)      { n.tuning = semitones }
func (n *knowingNet) Hear(float32)                { n.heard++ }
func (n *knowingNet) Restart()                    { n.heard, n.end, n.restarts = 0, 0, n.restarts+1 }
func (n *knowingNet) Weights() (float64, float64) { return n.arithmetic, n.weight }
func (n *knowingNet) Sounds() float64             { return n.sounds }
func (n *knowingNet) Sure() chordnet.Sure         { return n.sure }

// Answer knows all but the last second, as a real one does.
func (n *knowingNet) Answer() {
	n.answers++
	n.end = n.heard*10/chordnet.Rate - 10
}

func (n *knowingNet) Chances(step int, out *[chordnet.Chances]float32) bool {
	if step < 0 || step >= n.end || len(n.chords) == 0 && !n.flat {
		return false
	}
	*out = [chordnet.Chances]float32{}
	if n.flat {
		for chord := range chords {
			out[chord] = 1.0 / chords
		}
		return true
	}
	out[n.chords[step/10%len(n.chords)]] = 1
	return true
}

func listensWith(t *testing.T, rate int, net Net) *Ear {
	t.Helper()
	ear, err := NewWith(rate, net)
	if err != nil {
		t.Fatal(err)
	}
	ear.Later(true)
	return ear
}

const splitterLate = 6500 * time.Millisecond

func TestANetChangesOnlyWhatIsHeardLater(t *testing.T) {
	t.Parallel()
	sound := strummed(16, inC, inG)
	alone := listens(t, earRate)
	alone.Hear(sound)
	net := &knowingNet{chords: []int{inF, inF, inA + minor, inA + minor}, weight: 0.5}
	ear := listensWith(t, earRate, net)
	ear.Hear(sound)

	if a, b := alone.state(0), ear.state(0); a.Now != b.Now || a.Next != b.Next || !slices.Equal(a.Past, b.Past) {
		t.Errorf("live it hears %s with a net and %s without", written(b.Past), written(a.Past))
	}
	s := ear.state(splitterLate) // 9.5 s after the start
	if got := written(s.Past); got != "F Am F Am" || s.Now.Chord.Name() != "F" || !s.HasNext || s.Next.Chord.Name() != "Am" {
		t.Fatalf("later it hears %s and then %+v, want the chords of the net", got, s)
	}
	for i, each := range append(s.Past[1:], s.Now, s.Next) {
		if want := time.Duration(2*i+2) * time.Second; (each.From - want).Abs() > 100*time.Millisecond {
			t.Errorf("%s begins at %v, want %v", each.Chord.Name(), each.From, want)
		}
	}
}

func TestANetHasItsOwnLimitsForWhatIsSure(t *testing.T) {
	t.Parallel()
	// The net below is always certain, but nothing is ever as likely as 1.
	for name, test := range map[string]struct {
		sure      chordnet.Sure
		now, next bool
		third     Third
	}{
		"none":           {chordnet.Sure{}, true, true, Major},
		"root":           {chordnet.Sure{Root: 1}, false, false, Major},
		"root, next":     {chordnet.Sure{Root: 1, Next: &chordnet.SureNext{Root: 0.5}}, false, true, Major},
		"next":           {chordnet.Sure{Next: &chordnet.SureNext{Root: 1}}, true, false, Major},
		"lately":         {chordnet.Sure{Lately: 1}, false, false, Major},
		"third":          {chordnet.Sure{Third: 1}, true, true, NoThird},
		"longer":         {chordnet.Sure{Longer: 1}, false, false, Major},
		"longer, next":   {chordnet.Sure{Next: &chordnet.SureNext{Longer: 1}}, true, false, Major},
		"next, empty":    {chordnet.Sure{Root: 1, Next: &chordnet.SureNext{}}, false, false, Major},
		"present":        {chordnet.Sure{Next: &chordnet.SureNext{Present: 1}}, true, false, Major},
		"lately, next":   {chordnet.Sure{Next: &chordnet.SureNext{Lately: 1}}, true, false, Major},
		"1.8 s of 2":     {chordnet.Sure{Next: &chordnet.SureNext{Heard: 1.8}}, true, true, Major},
		"2.2 s of 2":     {chordnet.Sure{Next: &chordnet.SureNext{Heard: 2.2}}, true, false, Major},
		"9 in 40 s of 6": {chordnet.Sure{Next: &chordnet.SureNext{Changes: 9}}, true, true, Major},
		"8 in 40 s of 6": {chordnet.Sure{Next: &chordnet.SureNext{Changes: 8}}, true, false, Major},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ear := listensWith(t, earRate, &knowingNet{chords: []int{inF, inF, inA + minor, inA + minor}, weight: 0.5, sure: test.sure})
			ear.Hear(strummed(16, inC, inG))
			s := ear.state(splitterLate)
			if s.Now.Sure != test.now || s.Next.Sure != test.next || s.Now.Chord.Third != test.third {
				t.Errorf("it hears %+v and then %+v, want sure %v and %v, and the third %v", s.Now, s.Next, test.now, test.next, test.third)
			}
		})
	}
}

// Drums and speech have no chord, and a net can know that where the arithmetic is sure of one.
func TestANetThatHearsNoChord(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		net  knowingNet
		want bool
	}{
		"a flat answer below the limit":    {knowingNet{flat: true, sounds: 0.2}, false},
		"a flat answer without a limit":    {knowingNet{flat: true}, true},
		"a flat answer at the limit":       {knowingNet{flat: true, sounds: 0.08}, true},
		"a certain answer above the limit": {knowingNet{chords: []int{inC}, sounds: 0.2}, true},
		"no answer":                        {knowingNet{sounds: 0.2}, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			test.net.arithmetic, test.net.weight = 0.2, 0.3
			ear := listensWith(t, earRate, &test.net)
			ear.Hear(strummed(12, inC))
			if s := ear.state(splitterLate); s.Sounds != test.want || test.want && s.Now.Chord.Name() != "C" {
				t.Errorf("a chord sounds: %t, %+v, want %t", s.Sounds, s.Now, test.want)
			}
			if s := ear.state(0); s.Now.Chord.Name() != "C" {
				t.Errorf("live it hears %+v, want C", s.Now)
			}
		})
	}
}

func TestANetThatSaysNothingChangesNothing(t *testing.T) {
	t.Parallel()
	ear := listensWith(t, earRate, &knowingNet{})
	ear.Hear(strummed(16, inC, inA+minor, inF, inG))
	s := ear.state(splitterLate)
	if got := written(append(s.Past, s.Now, s.Next)); got != "C Am F G C Am" {
		t.Errorf("heard %s, want the chords of the arithmetic, C Am F G C Am", got)
	}
}

// The last seconds of a song have no more sound after them. A player hears them later, and the
// chords that they have heard already keep their names.
func TestTheEndOfASongKeepsTheNamesOfTheNet(t *testing.T) {
	t.Parallel()
	for _, length := range []float64{16, 16.5} {
		ear := listensWith(t, earRate, &knowingNet{chords: []int{inF, inF, inA + minor, inA + minor}, weight: 0.5})
		ear.Hear(strummed(length, inC, inG))
		ear.End()
		for _, late := range []time.Duration{7, 5, 4, 3, 2} {
			s := ear.state(late * time.Second)
			for i, each := range append(s.Past, s.Now) {
				if want := []string{"F", "Am"}[i%2]; each.Chord.Name() != want {
					t.Errorf("%v s of sound, %d s before their end: chord %d is %s, want %s", length, late, i, each.Chord.Name(), want)
				}
			}
		}
		ear.Restart()
		ear.Hear(strummed(8, inC, inG))
		if s := ear.state(time.Second); s.Now.Chord.Name() != "G" {
			t.Errorf("in the next song, it hears %+v 1 s back, want G", s.Now)
		}
	}
}

func TestAnEndWithoutANet(t *testing.T) {
	t.Parallel()
	ear := listens(t, earRate)
	ear.Hear(strummed(8, inC, inG))
	before := ear.state(0)
	ear.End()
	if after := ear.state(0); before.Now != after.Now {
		t.Errorf("the end changes %+v to %+v", before.Now, after.Now)
	}
}

func TestANetHearsItsOwnRateAndOnlyWhenItIsNeeded(t *testing.T) {
	t.Parallel()
	net := &knowingNet{chords: []int{inF}, weight: 0.5}
	ear, err := NewWith(48000, net)
	if err != nil {
		t.Fatal(err)
	}
	second := make([]float32, 48000)
	ear.Hear(second)
	if net.heard != 0 || net.answers != 0 {
		t.Errorf("the net heard %d samples and answered %d times, though nobody hears the sound later", net.heard, net.answers)
	}
	ear.Later(true)
	ear.Hear(second[:4800]) // It begins with the next tenth of a second.
	ear.Hear(second)
	if math.Abs(float64(net.heard)-chordnet.Rate) > 10 || net.answers != 1 {
		t.Errorf("the net heard %d samples in a second and answered %d times, want %d and one answer", net.heard, net.answers, chordnet.Rate)
	}
	ear.Later(false)
	ear.Hear(second[:4800])
	before := net.heard
	ear.Hear(second)
	if net.heard != before {
		t.Errorf("the net heard %d more samples after nobody needed it", net.heard-before)
	}
}

// Somebody switches from the phone to the split song in the middle of a song. What the net
// says has to be at the right place then too.
func TestANetThatBeginsInTheMiddle(t *testing.T) {
	t.Parallel()
	net := &knowingNet{chords: []int{inF, inF, inA + minor, inA + minor}, weight: 0.5}
	ear := listensWith(t, earRate, net)
	ear.Later(false)
	sound := strummed(24, inC, inG)
	ear.Hear(sound[:7*earRate-10])
	ear.Later(true)
	ear.Hear(sound[7*earRate-10:])
	s := ear.state(splitterLate) // 17.5 s, or 10.5 s of the net
	if got := s.Now; got.Chord.Name() != "Am" || (got.From-17*time.Second).Abs() > 100*time.Millisecond {
		t.Errorf("heard %s from %v, want Am from 17s", got.Chord.Name(), got.From)
	}
	if first := s.Past[0]; first.Chord.Name() != "C" {
		t.Errorf("the first chord is %s, want the C that the arithmetic heard", first.Chord.Name())
	}
}

func TestARestartForgetsTheNetToo(t *testing.T) {
	t.Parallel()
	ear := listensWith(t, earRate, &knowingNet{chords: []int{inF, inF, inA + minor, inA + minor}, weight: 0.5})
	sound := strummed(12, inC, inG)
	ear.Hear(sound)
	before := ear.state(splitterLate)
	past := slices.Clone(before.Past)
	ear.Restart()
	if s := ear.state(0); s.Sounds || len(s.Past) > 0 {
		t.Errorf("after a restart it knows %+v", s)
	}
	ear.Hear(sound)
	if after := ear.state(splitterLate); after.Now != before.Now || after.Next != before.Next || !slices.Equal(after.Past, past) {
		t.Errorf("after a restart %s | %+v, want %s | %+v", written(after.Past), after.Now, written(past), before.Now)
	}
}

func TestNothingIsGarbageWithANet(t *testing.T) {
	ear := listensWith(t, 48000, &knowingNet{chords: []int{inF}, weight: 0.5})
	block := make([]float32, 48000)
	var s State
	if found := testing.AllocsPerRun(12, func() {
		ear.Hear(block)
		ear.At(ear.Heard()-splitterLate, &s)
	}); found > 0 {
		t.Errorf("%v allocations for each second, want none", found)
	}
}

func TestANetThatFindsNoRate(t *testing.T) {
	t.Parallel()
	if _, err := NewWith(1, &knowingNet{}); err == nil {
		t.Error("one sample a second works, want an error")
	}
}

func BenchmarkSecondHearing(b *testing.B) {
	s := newSecondHearing(earRate, &knowingNet{chords: []int{inF, inG}, weight: 0.5, heard: 1 << 30})
	s.on = true
	var fits [chords]float64
	for range 2 * revised {
		s.hear(&fits, false, freeChange, 0)
	}
	for b.Loop() {
		s.again()
	}
}

// The net counts alone here, so this fails when its files, its frames, or its tenths of a second
// are wrong.
func TestTheNetOfTheProgramKnowsChords(t *testing.T) {
	t.Parallel()
	model, err := chordnet.Own()
	if err != nil {
		t.Fatal(err)
	}
	ear := listensWith(t, earRate, netAlone{chordnet.New(model)})
	ear.Hear(strummed(18, inC, inA+minor, inF, inG))
	s := ear.state(splitterLate)
	if got := written(append(s.Past, s.Now, s.Next)); got != "C Am F G C Am F" {
		t.Errorf("heard %s, want C Am F G C Am F", got)
	}
}

type netAlone struct{ *chordnet.Net }

func (netAlone) Weights() (float64, float64) { return 0, 0.3 }
