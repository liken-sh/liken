package chordnet

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func numbersOf(t testing.TB, path ...string) []float32 {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(path...))
	if err != nil {
		t.Fatal(err)
	}
	numbers := make([]float32, len(body)/4)
	for i := range numbers {
		numbers[i] = math.Float32frombits(binary.LittleEndian.Uint32(body[4*i:]))
	}
	return numbers
}

// answerTo plays frames to a net, and returns the first step of its answer with all chances.
func answerTo(t testing.TB, net *Net, frames []float32) (first int, all []float32) {
	t.Helper()
	for ; len(frames) >= Bins; frames = frames[Bins:] {
		net.hear((*[Bins]float32)(frames))
	}
	net.Answer()
	var chances [Chances]float32
	for first = 0; !net.Chances(first, &chances); first++ {
	}
	for step := first; net.Chances(step, &chances); step++ {
		all = append(all, chances[:]...)
	}
	return first, all
}

func compare(t *testing.T, got, want []float32) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d numbers, want %d", len(got), len(want))
	}
	var worst float64
	where := 0
	for i := range want {
		// Below a millionth, a chance says nothing.
		if off := math.Abs(float64(got[i]-want[i])) / max(float64(want[i]), 1e-6); off > worst {
			worst, where = off, i
		}
	}
	t.Logf("%d numbers, the worst one off by %.2g", len(want), worst)
	if worst > 1e-3 {
		t.Errorf("number %d of answer %d is %v, want %v", where%Chances, where/Chances, got[where], want[where])
	}
}

// The files in testdata come from PyTorch, with a small net of random weights and made-up frames.
func TestANetAnswersAsPyTorchDoes(t *testing.T) {
	t.Parallel()
	for directory, wantFirst := range map[string]int{"testdata": 19, "testdata/input": 38} {
		t.Run(directory, func(t *testing.T) {
			t.Parallel()
			model, err := Read(directory)
			if err != nil {
				t.Fatal(err)
			}
			net := newNet(model, 40, 60)
			frames, want := numbersOf(t, "testdata", "frames.f32"), numbersOf(t, directory, "answers.f32")
			for range 2 {
				first, got := answerTo(t, net, frames)
				if first != wantFirst {
					t.Errorf("the first step is %d, want %d", first, wantFirst)
				}
				compare(t, got, want)
				net.Restart()
			}
		})
	}
}

func TestNothingIsGarbage(t *testing.T) {
	for _, directory := range []string{"testdata", "testdata/input"} {
		model, err := Read(directory)
		if err != nil {
			t.Fatal(err)
		}
		net, sound := New(model), madeUp(1)
		if found := testing.AllocsPerRun(12, func() {
			for _, sample := range sound {
				net.Hear(sample)
			}
			net.Answer()
		}); found > 0 {
			t.Errorf("%v allocations for each second with %s, want none", found, directory)
		}
	}
}

// A file can have weights that are each fine and make no sense together.
func TestAnAnswerThatIsNoNumber(t *testing.T) {
	t.Parallel()
	model, err := Read("testdata")
	if err != nil {
		t.Fatal(err)
	}
	net := newNet(model, 40, 60)
	frames := numbersOf(t, "testdata", "frames.f32")
	net.hear((*[Bins]float32)(frames))
	for range 40 {
		net.hear((*[Bins]float32)(frames))
	}
	net.last[0] = float32(math.NaN())
	net.remember()
	net.Answer()
	var chances [Chances]float32
	for step := range 30 {
		if net.Chances(step, &chances) && chances[0] != chances[0] {
			t.Fatalf("the step %d has the chances %v, want none", step, chances)
		}
	}
	if net.Chances(-1, &chances) || net.Chances(1000, &chances) {
		t.Error("there are chances for steps that the answer doesn't have")
	}
}

// The tuning moves the bins as chordear moves its own.
func TestATunedFrame(t *testing.T) {
	t.Parallel()
	model, err := Read("testdata")
	if err != nil {
		t.Fatal(err)
	}
	net := newNet(model, 40, 60)
	var frame [Bins]float32
	frame[30], frame[Bins-1] = 1, 1
	net.Tune(-0.5) // one and a half thirds of a semitone too low
	net.hear(&frame)
	row := net.layers[0].frames[0][1:]
	if row[31] != 0.5 || row[32] != 0.5 || row[30] != 0 || row[Bins-1] != 0 {
		t.Errorf("around the note there is %v and at the end %v, want it a bin and a half higher", row[29:34], row[Bins-1])
	}
}
