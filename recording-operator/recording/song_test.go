package recording

import (
	"fmt"
	"math"
	"slices"
	"testing"
	"time"
)

const (
	second = 48_000
	reel   = "5b0e"
	open   = -1
)

// attempt returns a take of the only layer, with places in seconds.
func attempt(id string, from, length, at float64, over string) Take {
	t := Take{ID: id, Layer: "l1", Recording: TakeRecording{UID: reel}, From: int64(from * second), At: int64(at * second), Over: over}
	if length != open {
		frames := int64(length * second)
		t.Frames = &frames
	}
	return t
}

// said returns the pieces of the layer when it plays a take, such as
// "t1 20+48@0" for 48 s from second 20 of the file at the start of the song.
func said(s *Song, take string) []string {
	var out []string
	for _, p := range s.Pieces(Layer{ID: "l1", Take: take}) {
		text := fmt.Sprintf("%s %v+%v@%v", p.Take.ID, float64(p.From)/second, float64(p.Frames)/second, float64(p.At)/second)
		if p.Open {
			text = fmt.Sprintf("%s %v+…@%v", p.Take.ID, float64(p.From)/second, float64(p.At)/second)
		}
		out = append(out, text)
	}
	return out
}

func TestALayerPlaysItsTakeAndWhatThatOneIsOver(t *testing.T) {
	t.Parallel()
	thrown := attempt("gone", 0, 10, 0, "")
	thrown.ThrownAway = true
	takes := []Take{
		attempt("whole", 20, 48, 0, ""),
		attempt("chorus", 100, 6, 24, "whole"),
		attempt("ending", 200, 10, 40, "chorus"),
		attempt("inside", 300, 2, 25, "chorus"),
		attempt("early", 400, 4, -1, "whole"),
		attempt("covers", 500, 60, -2, "whole"),
		attempt("over nothing", 600, 1, 3, "missing"),
		attempt("over the thrown", 700, 2, 4, "gone"),
		attempt("a", 800, 1, 0, "b"), attempt("b", 810, 5, 0, "a"),
		thrown,
	}
	cases := []struct {
		take string
		want []string
	}{
		{"whole", []string{"whole 20+48@0"}},
		{"chorus", []string{"whole 20+24@0", "chorus 100+6@24", "whole 50+18@30"}},
		{"ending", []string{"whole 20+24@0", "chorus 100+6@24", "whole 50+10@30", "ending 200+10@40"}},
		{"inside", []string{"whole 20+24@0", "chorus 100+1@24", "inside 300+2@25", "chorus 103+3@27", "whole 50+18@30"}},
		{"early", []string{"early 400+4@-1", "whole 23+45@3"}},
		{"covers", []string{"covers 500+60@-2"}},
		{"over nothing", []string{"over nothing 600+1@3"}},
		{"over the thrown", []string{"gone 0+4@0", "over the thrown 700+2@4", "gone 6+4@6"}},
		{"a", []string{"a 800+1@0", "b 811+4@1"}},
		{"gone", nil},
		{"missing", nil},
		{"", nil},
	}
	for _, c := range cases {
		t.Run(c.take, func(t *testing.T) {
			song := &Song{Spec: SongSpec{SampleRate: second, Takes: takes}}
			if got := said(song, c.take); !slices.Equal(got, c.want) {
				t.Errorf("the layer plays %q, want %q", got, c.want)
			}
		})
	}
}

func TestATakeWithoutAnEndStopsAtTheNextOneOrWithItsRecording(t *testing.T) {
	t.Parallel()
	first, next := attempt("t1", 10, open, 0, ""), attempt("t2", 40, open, 0, "")
	elsewhere := attempt("t3", 15, open, 0, "")
	elsewhere.Recording.UID = "77aa"
	cases := []struct {
		name   string
		frames int64
		takes  []Take
		want   []string
	}{
		{"nobody knows the end", 0, []Take{first, elsewhere}, []string{"t1 10+…@0"}},
		{"the next take", 0, []Take{next, first, elsewhere}, []string{"t1 10+30@0"}},
		{"the end of the Recording", 25 * second, []Take{first, elsewhere}, []string{"t1 10+15@0"}},
		{"both", 90 * second, []Take{first, next}, []string{"t1 10+30@0"}},
		{"a Recording that lost the take", 5 * second, []Take{first}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			song := &Song{Spec: SongSpec{SampleRate: second, Takes: c.takes}, Status: SongStatus{Recordings: []SongRecording{{UID: reel, Frames: c.frames}}}}
			if got := said(song, "t1"); !slices.Equal(got, c.want) {
				t.Errorf("the layer plays %q, want %q", got, c.want)
			}
		})
	}
}

// broken is a take of 48 seconds from second 20 of the file. Its session lost 2 seconds
// of sound at second 30, and 1 at second 50.
func broken(id, over string) Take {
	t := attempt(id, 20, 48, 0, over)
	t.Breaks = []Break{{From: 30 * second, At: 12 * second}, {From: 50 * second, At: 33 * second}}
	return t
}

func TestATakeGoesOnLaterAfterABreak(t *testing.T) {
	t.Parallel()
	never, back, late := broken("never", ""), broken("back", ""), broken("late", "")
	never.Frames, never.Recording.UID = nil, "another"
	back.Breaks = []Break{{From: 30 * second, At: 8 * second}, {From: 25 * second, At: 20 * second}, {From: 40 * second, At: 21 * second}}
	late.Breaks = append(late.Breaks, Break{From: 68 * second, At: 52 * second})
	first := broken("first", "")
	first.Breaks = []Break{{From: 20 * second, At: 3 * second}, {From: 30 * second, At: 12 * second}}
	takes := []Take{
		broken("t1", ""), never, back, late, first,
		attempt("across", 100, 6, 9, "t1"),
		attempt("inside", 100, 2, 13, "t1"),
		attempt("in the hole", 100, 1, 10.5, "t1"),
		attempt("whole", 200, 60, 0, ""), broken("over another", "whole"),
	}
	cases := []struct {
		take string
		want []string
	}{
		{"t1", []string{"t1 20+10@0", "t1 30+20@12", "t1 50+18@33"}},
		{"never", []string{"never 20+10@0", "never 30+20@12", "never 50+…@33"}},
		{"across", []string{"t1 20+9@0", "across 100+6@9", "t1 33+17@15", "t1 50+18@33"}},
		{"inside", []string{"t1 20+10@0", "t1 30+1@12", "inside 100+2@13", "t1 33+17@15", "t1 50+18@33"}},
		{"in the hole", []string{"t1 20+10@0", "in the hole 100+1@10.5", "t1 30+20@12", "t1 50+18@33"}},
		{"over another", []string{"over another 20+10@0", "over another 30+20@12", "over another 50+18@33", "whole 251+9@51"}},
		{"back", []string{"back 20+8@0", "back 30+10@8", "back 40+28@21"}},
		{"late", []string{"late 20+10@0", "late 30+20@12", "late 50+18@33"}},
		{"first", []string{"first 20+10@0", "first 30+38@12"}},
	}
	for _, c := range cases {
		t.Run(c.take, func(t *testing.T) {
			song := &Song{Spec: SongSpec{SampleRate: second, Takes: takes}}
			if got := said(song, c.take); !slices.Equal(got, c.want) {
				t.Errorf("the layer plays %q, want %q", got, c.want)
			}
		})
	}
	song := &Song{Spec: SongSpec{SampleRate: second, Takes: takes, Layers: []Layer{{Take: "t1"}}}}
	if got := song.Length(); got != 51*second {
		t.Errorf("the length is %d frames, want 51 s", got)
	}
}

// While somebody plays over a stretch, nobody knows where the older take
// returns.
func TestATakeThatIsStillOpenHidesWhatIsUnderIt(t *testing.T) {
	t.Parallel()
	song := &Song{Spec: SongSpec{SampleRate: second, Takes: []Take{attempt("t1", 20, 48, 0, ""), attempt("t2", 100, open, 24, "t1")}}}
	if got, want := said(song, "t2"), []string{"t1 20+24@0", "t2 100+…@24"}; !slices.Equal(got, want) {
		t.Errorf("the layer plays %q, want %q", got, want)
	}
}

func TestAFileWithAnotherRateTakesTheSameTime(t *testing.T) {
	t.Parallel()
	frames := int64(4 * 44_100)
	song := &Song{
		Spec: SongSpec{SampleRate: second, Takes: []Take{
			{ID: "t1", Recording: TakeRecording{UID: "old"}, From: 44_100, Frames: &frames},
			attempt("t2", 0, 1, 2, "t1"),
		}},
		Status: SongStatus{Recordings: []SongRecording{{UID: "old", SampleRate: 44_100}}},
	}
	got := song.Pieces(Layer{Take: "t2"})
	last := got[len(got)-1]
	if last.From != 4*44_100 || last.Frames != 44_100 || last.At != 3*second || last.End != 4*second {
		t.Errorf("the last piece is %+v, want 1 s from second 4 of the file at second 3 of the song", last)
	}
}

func TestTheLengthOfASong(t *testing.T) {
	t.Parallel()
	takes := []Take{attempt("t1", 20, 48, 0, ""), attempt("t2", 100, 60, 0, ""), attempt("t3", 200, open, 40, ""), attempt("t4", 90, 2, -5, ""), attempt("t5", 80, 3, 10, "t1")}
	cases := []struct {
		name   string
		layers []Layer
		want   int64
	}{
		{"no layer", nil, 0},
		{"the longest one, also when it is muted", []Layer{{Take: "t1"}, {Take: "t2", Muted: true}}, 60},
		{"a take that nobody chose", []Layer{{Take: "t1"}}, 48},
		{"a take that is being played", []Layer{{Take: "t1"}, {Take: "t3"}}, 48},
		{"a take that ended before the start", []Layer{{Take: "t4"}}, 0},
		{"the end of the take under a stretch", []Layer{{Take: "t5"}}, 48},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			song := &Song{Spec: SongSpec{SampleRate: second, Takes: takes, Layers: c.layers}}
			if got := song.Length(); got != c.want*second {
				t.Errorf("the length is %d frames, want %d s", got, c.want)
			}
		})
	}
}

func counted(beatsPerMinute float64, beats, unit, bars int) *Click {
	return &Click{BeatsPerMinute: beatsPerMinute, Beats: beats, Unit: unit, CountInBars: bars}
}

func TestABarLineIsWhereItsClickIs(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		click *Click
		line  int64
		want  int64
	}{
		{"4/4 at 120", counted(120, 4, 4, 1), 3, 6 * second},
		{"6/8 at 120 counts eighths", counted(120, 6, 8, 1), 2, 6 * second},
		{"a tempo without whole frames doesn't add up its error", counted(97, 4, 4, 1), 100, 11_876_289},
		{"before the start", counted(120, 4, 4, 1), -1, -2 * second},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bars, has := (&Song{Spec: SongSpec{SampleRate: second, Click: c.click}}).Bars()
			if got := bars.Line(c.line); !has || got != c.want {
				t.Errorf("line %d is %d (%t), want %d", c.line, got, has, c.want)
			}
		})
	}
}

func TestASongHasBarsWhenItsLayersWerePlayedToATempo(t *testing.T) {
	t.Parallel()
	click, grid, layers := counted(120, 4, 4, 1), &Grid{BeatsPerMinute: 120}, []Layer{{ID: "l1"}}
	cases := []struct {
		name string
		spec SongSpec
		want bool
	}{
		{"a new song", SongSpec{Click: click}, true},
		{"layers with a grid", SongSpec{Click: click, Grid: grid, Layers: layers}, true},
		{"layers without a grid", SongSpec{Click: click, Layers: layers}, false},
		{"no tempo", SongSpec{Layers: layers}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.spec.SampleRate = second
			if _, has := (&Song{Spec: c.spec}).Bars(); has != c.want {
				t.Errorf("the song has bars: %t, want %t", has, c.want)
			}
		})
	}
}

func TestTheLinesAroundAPlace(t *testing.T) {
	t.Parallel()
	cases := []struct {
		place         float64
		before, after int64
	}{
		{0, -1, 1}, {4, 1, 3}, {4.01, 1, 3}, {3.99, 1, 3}, {5, 2, 3}, {5.9, 2, 3}, {-1, -1, 0},
	}
	bars, _ := (&Song{Spec: SongSpec{SampleRate: second, Click: counted(120, 4, 4, 1)}}).Bars()
	for _, c := range cases {
		t.Run(fmt.Sprint(c.place), func(t *testing.T) {
			place := int64(c.place * second)
			if before, after := bars.Before(place), bars.After(place); before != c.before || after != c.after {
				t.Errorf("the lines are %d and %d, want %d and %d", before, after, c.before, c.after)
			}
		})
	}
}

func frames(seconds float64) int64 { return int64(math.Round(seconds * second)) }

func TestACountInBeginsWithABeatOne(t *testing.T) {
	t.Parallel()
	grid, layers := &Grid{BeatsPerMinute: 120}, []Layer{{ID: "l1"}}
	cases := []struct {
		name          string
		click         *Click
		grid          *Grid
		place         float64
		from, beatOne float64
	}{
		{"the start", counted(120, 4, 4, 1), grid, 0, -2, 0},
		{"two bars", counted(120, 4, 4, 2), grid, 0, -4, 0},
		{"none", counted(120, 4, 4, 0), grid, 8, 8, 0},
		{"a bar line", counted(120, 4, 4, 1), grid, 8, 6, 0},
		{"the middle of a bar", counted(120, 4, 4, 1), grid, 9, 6, 0},
		{"not on a beat", counted(120, 4, 4, 1), grid, 8.2, 6.2, 8.2},
		{"no grid", counted(120, 4, 4, 1), nil, 8, 6, 8},
		{"no tempo", nil, nil, 8, 4, 8},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			song := &Song{Spec: SongSpec{SampleRate: second, Click: c.click, Grid: c.grid, Layers: layers}}
			from, beatOne := song.CountIn(frames(c.place))
			if from != frames(c.from) || beatOne != frames(c.beatOne) {
				t.Errorf("it runs from frame %d with beat 1 at %d, want second %v and %v", from, beatOne, c.from, c.beatOne)
			}
		})
	}
}

func TestLayersNeedAScreenAndAPlayback(t *testing.T) {
	t.Parallel()
	layers, screen := &Layers{Playback: "computer"}, &Screen{}
	cases := []struct {
		name string
		spec RecorderSpec
		want *Layers
	}{
		{"both", RecorderSpec{Screen: screen, Layers: layers}, layers},
		{"no screen", RecorderSpec{Layers: layers}, nil},
		{"no playback", RecorderSpec{Screen: screen, Layers: &Layers{}}, nil},
		{"no layers", RecorderSpec{Screen: screen}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.spec.PlaysLayers(); got != c.want {
				t.Errorf("the layers are %v, want %v", got, c.want)
			}
		})
	}
}

func TestTheRoundTripIsKnownOnceSomebodyMeasuredIt(t *testing.T) {
	t.Parallel()
	cases := []struct {
		written string
		want    time.Duration
		known   bool
	}{{"6.08ms", 6080 * time.Microsecond, true}, {"0ms", 0, true}, {"", 0, false}}
	for _, c := range cases {
		t.Run(c.written, func(t *testing.T) {
			if got, known := (Layers{RoundTrip: c.written}).Late(); got != c.want || known != c.known {
				t.Errorf("it is %v (%t), want %v (%t)", got, known, c.want, c.known)
			}
		})
	}
}
