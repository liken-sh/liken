package chordnet

import (
	"math"
	"testing"
)

// madeUp has five notes that fade, and a tone that rises from 200 to 3400 Hz.
func madeUp(seconds int) []float32 {
	out := make([]float32, seconds*Rate)
	for i := range out {
		at := float64(i) / Rate
		sum := 0.05 * math.Sin(2*math.Pi*(200*at+400*at*at))
		for _, note := range [][3]float64{{41.2, 0.2, 0}, {110, 0.1, 1}, {261.63, 0.1, 2}, {1318.5, 0.05, 3}, {3520, 0.02, 4}} {
			sum += note[1] * math.Sin(2*math.Pi*note[0]*at+note[2]) * (1 - 0.2*at)
		}
		out[i] = float32(sum)
	}
	return out
}

// The file has every 13th frame of the same sound from the filters in NumPy.
func TestTheSpectrumIsTheOneThatTheNetLearnedWith(t *testing.T) {
	t.Parallel()
	want := numbersOf(t, "testdata", "spectrum.f32")
	s := newSpectrum(512)
	for range 2 {
		var got []float32
		count := 0
		for _, sample := range madeUp(4) {
			s.hear(sample, func(frame *[Bins]float32) {
				if count%13 == 0 && count < 130 {
					got = append(got, frame[:]...)
				}
				count++
			})
		}
		if len(got) != len(want) {
			t.Fatalf("got %d numbers, want %d", len(got), len(want))
		}
		for i := range want {
			if off := math.Abs(float64(got[i] - want[i])); off > 1e-4 || off > 1e-3*float64(want[i]) && want[i] > 1e-2 {
				t.Fatalf("bin %d of frame %d is %v, want %v", i%Bins, i/Bins*13, got[i], want[i])
			}
		}
		s.reset()
	}
}

func BenchmarkSpectrum(b *testing.B) {
	s, sound := newSpectrum(512), madeUp(1)
	b.ReportAllocs()
	for b.Loop() {
		for _, sample := range sound {
			s.hear(sample, func(*[Bins]float32) {})
		}
	}
}
