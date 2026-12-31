package chordear

import "math"

const (
	// earRate is the rate at which the Ear works, in samples a second. The highest note that it
	// fits, with some overtones, is below half of it.
	earRate = 12000

	// zeros is how many zero crossings of the low-pass filter lie on each side of its middle.
	zeros = 12
)

// resampler brings sound to earRate. It delays it by about a millisecond.
type resampler struct {
	up, down int
	taps     []float32 // the filter, at up times the rate that comes in
	past     []float32 // the last samples, the oldest at next
	next     int
	phase    int
}

func newResampler(rate int) *resampler {
	divisor := greatestDivisor(rate, earRate)
	r := &resampler{up: earRate / divisor, down: rate / divisor}
	if r.up == r.down {
		return r
	}
	// The filter ends at 0.46 of the lower one of the two rates.
	step := float64(max(r.up, r.down)) / 0.92
	half := int(math.Ceil(zeros * step))
	width := (2*half+r.up)/r.up + 1
	r.taps = make([]float32, width*r.up)
	for i := range r.taps {
		x := float64(i - half)
		if math.Abs(x) >= float64(half) {
			continue
		}
		window := 0.5 + 0.5*math.Cos(math.Pi*x/float64(half))
		r.taps[i] = float32(sinc(x/step) / step * window * float64(r.up))
	}
	r.past = make([]float32, width)
	return r
}

func sinc(x float64) float64 {
	if x == 0 {
		return 1
	}
	return math.Sin(math.Pi*x) / (math.Pi * x)
}

func greatestDivisor(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

// push takes one sample and gives those that follow from it to out.
func (r *resampler) push(sample float32, out func(float32)) {
	if r.taps == nil {
		out(sample)
		return
	}
	r.past[r.next] = sample
	r.next = (r.next + 1) % len(r.past)
	for ; r.phase < r.up; r.phase += r.down {
		var sum float32
		at := r.next // One after the newest.
		for tap := r.phase; tap < len(r.taps); tap += r.up {
			at--
			if at < 0 {
				at = len(r.past) - 1
			}
			sum += r.taps[tap] * r.past[at]
		}
		out(sum)
	}
	r.phase -= r.up
}

func (r *resampler) reset() {
	clear(r.past)
	r.next, r.phase = 0, 0
}
