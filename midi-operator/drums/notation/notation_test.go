package notation

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// notes lists the notes of a pattern as "start key velocity". A quarter note
// has 480 ticks.
func notes(t *testing.T, text string) []string {
	t.Helper()
	file, err := Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	var list []string
	for _, note := range file.Notes {
		list = append(list, fmt.Sprintf("%d %d %d", note.Start, note.Key, note.Velocity))
	}
	return list
}

func TestPatterns(t *testing.T) {
	cases := []struct {
		name, text string
		want       []string
	}{
		{"one line", "tempo 100\nbar 1\nkick 9.1.", []string{"0 36 126", "960 36 14"}},
		{"spaces and comments", "# A beat\n\ntempo 100 # slow\nbar 1\nkick 9. 1.\n", []string{"0 36 126", "960 36 14"}},
		{"3/4", "tempo 100\nmeter 3/4\nbar 1\nkick 9..\nbar 2\nkick ..9", []string{"0 36 126", "2400 36 126"}},
		{"6/8", "tempo 100\nmeter 6/8\nbar 1\nkick 9..9..", []string{"0 36 126", "720 36 126"}},
		{"one line in two bars", "tempo 100\nbars 1 3\nkick 9...\nbar 3\nrim 9...", []string{"0 36 126", "3840 36 126", "3840 37 126"}},
		{"eighths that swing", "tempo 100\nswing 8 60\nbar 1\nhat 11.. ....", []string{"0 42 14", "288 42 14"}},
		{"sixteenths between them", "tempo 100\nswing 8 60\nbar 1\nhat 1111 .... .... ....", []string{"0 42 14", "144 42 14", "288 42 14", "384 42 14"}},
		{"triplets don't swing", "tempo 100\nswing 8 60\nbar 1\nhat 1.1 ... ... ...", []string{"0 42 14", "320 42 14"}},
		{"24 triplets don't swing", "tempo 100\nswing 8 60\nbar 1\nhat 111 111 ... ... ... ... ... ...", []string{"0 42 14", "80 42 14", "160 42 14", "240 42 14", "320 42 14", "400 42 14"}},
		{"48 triplets don't swing", "tempo 100\nswing 16 60\nbar 1\nhat 111111...... ............ ............ ............", []string{"0 42 14", "40 42 14", "80 42 14", "120 42 14", "160 42 14", "200 42 14"}},
		// At 100 quarter notes a minute, 10 ms are 8 ticks.
		{"late", "tempo 100\nlate snare 10\nbar 1\nsnare 9.9.", []string{"8 38 126", "968 38 126"}},
		{"early, but not before the bar", "tempo 100\nearly ride 10\nbar 1\nride 9.9.", []string{"0 51 126", "952 51 126"}},
		{"a flam", "tempo 100\nbar 1\nsnare .f..", []string{"460 38 45", "480 38 126"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := notes(t, c.text); !slices.Equal(got, c.want) {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestTheFileHasTheTempoTheMeterAndTheBars(t *testing.T) {
	file, err := Parse("tempo 84\nmeter 6/8\nbar 1\ncrash 9.....\nbar 2\ncrash .....9")
	if err != nil {
		t.Fatal(err)
	}
	if file.QuarterNotesPerMinute != 84 || file.Beats != 6 || file.Unit != 8 || file.Bars() != 2 {
		t.Errorf("the file has the tempo %v, the meter %d/%d, and %d bars", file.QuarterNotesPerMinute, file.Beats, file.Unit, file.Bars())
	}
	// A cymbal rings, and ends with the file at the latest.
	if first, last := file.Notes[0], file.Notes[1]; first.Length != 940 || last.Length != 240 {
		t.Errorf("the cymbals last %d and %d ticks, want 940 and 240", first.Length, last.Length)
	}
}

func TestMistakesInThePatternNameTheirLine(t *testing.T) {
	cases := []struct{ text, want string }{
		{"", "the pattern has no tempo, want a line such as: tempo 104"},
		{"tempo 100", "the pattern has no notes"},
		{"tempo fast", `line 1: tempo is "fast", want quarter notes in a minute, from 20 to 300`},
		{"tempo 500", `line 1: tempo is "500"`},
		{"meter 4", `line 1: meter is "4", want one such as 3/4`},
		{"meter x/4", `line 1: meter is "x/4", want one such as 3/4`},
		{"swing 8", `line 1: swing is "8", want 8 or 16`},
		{"swing 4 60", `line 1: swing is "4 60", want 8 or 16`},
		{"swing 8 80", `line 1: swing is "8 80", want 8 or 16`},
		{"late drum 8", `line 1: found "drum 8", want a drum and 0 to 40 milliseconds`},
		{"early hat 90", `line 1: found "hat 90", want a drum and 0 to 40 milliseconds`},
		{"late hat", `line 1: found "hat", want a drum and 0 to 40 milliseconds`},
		{"\n# A comment\nbongos 9...", `line 3: there's no drum or setting named "bongos"`},
		{"tempo 100\nkick 9...", "line 2: kick comes before the first line with bars"},
		{"bar 1\nkick 9...", "line 2: kick comes before the tempo"},
		{"bars", "line 1: bars has no number"},
		{"bars 1-3", `line 1: the bar is "1-3", want a number from 1 to 64`},
		{"tempo 100\nbar 1\nkick 9......", "line 3: kick has 7 steps, which don't divide a bar of 4/4"},
		{"tempo 100\nbar 1\nkick", "line 3: kick has 0 steps, which don't divide a bar of 4/4"},
		{"tempo 100\nbar 1\nkick 9.x.", "line 3: kick has the step 'x', want 1 to 9, f for a flam, or a dot"},
		{"tempo 100\nbar 1\nsnare f...", "line 3: snare has a flam on the first step"},
		{"tempo 100\nbar 1\nkick 9...\ntempo 90", "line 4: tempo has to come before the first drum"},
	}
	for _, c := range cases {
		t.Run(c.want, func(t *testing.T) {
			if _, err := Parse(c.text); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("the error is %v, want %s", err, c.want)
			}
		})
	}
}
