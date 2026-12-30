package grid

import (
	"strings"
	"testing"
)

func TestTheSettingsOfAGrid(t *testing.T) {
	g := New()
	for _, line := range []string{"tempo 84", "meter 6/8", "swing 16 60"} {
		words := strings.Fields(line)
		if err := g.Setting(words[0])(words[1:]); err != nil {
			t.Fatal(err)
		}
	}
	if g.Tempo != 84 || g.Beats != 6 || g.Unit != 8 || g.SwingNote != TicksPerQuarterNote/4 || g.Swing != 60 {
		t.Errorf("the grid is %+v", g)
	}
	if g.Setting("late") != nil {
		t.Error("late is a setting of the grid, want none")
	}
	if got, want := g.BarLength(), 3*TicksPerQuarterNote; got != want {
		t.Errorf("a bar of 6/8 has %d ticks, want %d", got, want)
	}
}

func TestMistakesInASetting(t *testing.T) {
	cases := []struct{ line, want string }{
		{"tempo fast", `tempo is "fast", want quarter notes in a minute, from 20 to 300`},
		{"tempo 301", `tempo is "301"`},
		{"meter 4", `meter is "4", want one such as 3/4`},
		{"meter x/4", `meter is "x/4"`},
		{"meter 4/3", `meter is "4/3"`},
		{"swing 4 60", `swing is "4 60", want 8 or 16`},
		{"swing 8 80", `swing is "8 80"`},
	}
	for _, c := range cases {
		t.Run(c.line, func(t *testing.T) {
			g := New()
			words := strings.Fields(c.line)
			if err := g.Setting(words[0])(words[1:]); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("the error is %v, want %s", err, c.want)
			}
		})
	}
}

func TestTheStepsOfALine(t *testing.T) {
	cases := []struct {
		name  string
		grid  Grid
		steps int
		want  int
		err   string
	}{
		{"sixteenths", Grid{Tempo: 100, Beats: 4, Unit: 4, Bars: []int{1}}, 16, 120, ""},
		{"triplets", Grid{Tempo: 100, Beats: 4, Unit: 4, Bars: []int{1}}, 12, 160, ""},
		{"seven", Grid{Tempo: 100, Beats: 3, Unit: 4, Bars: []int{1}}, 7, 0, "root has 7 steps, which don't divide a bar of 3/4"},
		{"none", Grid{Tempo: 100, Beats: 4, Unit: 4, Bars: []int{1}}, 0, 0, "root has 0 steps"},
		{"no bars", Grid{Tempo: 100, Beats: 4, Unit: 4}, 16, 0, "root comes before the first line with bars"},
		{"no tempo", Grid{Beats: 4, Unit: 4, Bars: []int{1}}, 16, 0, "root comes before the tempo"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := c.grid.Step("root", c.steps)
			if got != c.want || c.err == "" && err != nil || c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)) {
				t.Errorf("a step has %d ticks, %v, want %d, %s", got, err, c.want, c.err)
			}
		})
	}
}

func TestTheBars(t *testing.T) {
	g := New()
	if err := g.SetBars([]string{"1", "3"}); err != nil || g.Last != 3 || len(g.Bars) != 2 {
		t.Errorf("the grid is %+v, %v", g, err)
	}
	if err := g.SetBars([]string{"2"}); err != nil || g.Last != 3 || len(g.Bars) != 1 {
		t.Errorf("the grid is %+v, %v", g, err)
	}
	for _, words := range [][]string{nil, {"0"}, {"65"}, {"1-3"}} {
		if err := g.SetBars(words); err == nil {
			t.Errorf("the bars %q are no mistake", words)
		}
	}
}

func TestSwung(t *testing.T) {
	const eighth, sixteenth, triplet = 240, 120, 160
	eighths, sixteenths := New(), New()
	eighths.Swing = 60
	sixteenths.Swing, sixteenths.SwingNote = 60, sixteenth
	cases := []struct {
		name           string
		grid           Grid
		at, step, want int
	}{
		{"on the beat", eighths, 480, eighth, 480},
		{"the second eighth", eighths, 720, eighth, 768},
		{"a sixteenth before it", eighths, 120, sixteenth, 144},
		{"a sixteenth after it", eighths, 360, sixteenth, 384},
		{"a triplet", eighths, 320, triplet, 320},
		{"the second sixteenth", sixteenths, 120, sixteenth, 144},
		{"an eighth while the sixteenths swing", sixteenths, 240, eighth, 240},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.grid.Swung(c.at, c.step); got != c.want {
				t.Errorf("%d moves to %d, want %d", c.at, got, c.want)
			}
		})
	}
}
