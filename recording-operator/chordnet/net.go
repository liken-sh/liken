package chordnet

import (
	"math"
	"slices"
)

const (
	// Kind names the layers below, and how the sound gets to them, in the description of a
	// model. A net with other layers is another kind.
	Kind = "chords-cqt-1"

	// Rate is the sample rate of the sound.
	Rate = 22050

	// Bins is how many numbers a frame has: seven octaves with thirds of a semitone.
	Bins = 252

	// Chances is how many numbers an answer has: 12 major chords from C on, 12 minor ones, and
	// none.
	Chances = 25

	layers = 10

	// A net has 12 major chords and 12 minor ones, or no chord and then 6 kinds of 12.
	fewAnswers  = 24
	mostAnswers = 73

	// loudness is how much sound the norms know, in seconds. The nets learned with this.
	loudness = 20

	// goesBack is how far an answer goes back, in seconds. The splitter is 6 to 8 s late, and an
	// answer can be a second old when somebody reads it.
	goesBack = 9

	// stepsKept is more than an answer has.
	stepsKept = 100
)

// The kinds of chords that the net knows, in its order.
const (
	major = iota
	minor
	suspendedFourth
	suspendedSecond
	diminished
	augmented
)

// layerNames are the names of the convolutions in a file.
var layerNames = [layers]string{"conv1a", "conv1b", "conv1c", "conv2a", "conv2b", "conv2c", "conv3a", "conv3b", "conv4a", "conv4b"}

// The sizes of the layers. A file can have smaller ones, but none that costs more time.
var (
	mostPlanes = [layers]int{16, 16, 16, 32, 32, 32, 64, 64, 80, 80}
	pooled     = [layers]int{1, 1, 3, 1, 1, 3, 1, 4, 1, 1} // how many bins become one after a layer
	narrows    = [layers]int{0, 0, 0, 0, 0, 0, 0, 0, 2, 2} // how many bins a layer loses
)

const (
	mostCells = 96
	lastBins  = 3 // of each plane of the last layer
)

// layer keeps what one convolution needs.
type layer struct {
	*convolution
	frames [3][]float32 // the last ones that came in
	count  int          // how many came in
	out    []float32    // planes before the norm
	norm   norm
	pool   int
}

// Net hears one stream of sound.
type Net struct {
	model    *Model
	spectrum *spectrum
	tuning   float64
	level    norm // of what comes in
	take     func(*[Bins]float32)
	layers   [layers]layer

	heard  int       // frames that came out of the last layer
	last   []float32 // the last of them, plane by plane, without empty bins
	ahead  recall
	back   recall
	past   [][]float32 // the last frames: what ahead says to the answer, and what goes into the gates of back
	logits []float32

	// sums has the last answer in steps of a tenth of a second, from first to before end.
	sums       [stepsKept][Chances]float32
	first, end int
}

// New returns a Net that has heard nothing.
func New(model *Model) *Net {
	frames := Rate / float64(model.hop)
	return newNet(model, int(loudness*frames), int(goesBack*frames))
}

func newNet(model *Model, loudness, goesBack int) *Net {
	n := &Net{model: model, spectrum: newSpectrum(model.hop), ahead: model.ahead.empty(), back: model.back.empty()}
	n.level, n.logits = newNorm(1, loudness), make([]float32, model.answers)
	n.take = n.hear
	bins := Bins
	for i := range n.layers {
		l := &n.layers[i]
		l.convolution, l.pool = &model.convolutions[i], pooled[i]
		for j := range l.frames {
			l.frames[j] = make([]float32, l.from*(bins+2))
		}
		bins -= narrows[i]
		l.out = make([]float32, l.to*(bins+2))
		l.norm = newNorm(l.to, loudness)
		bins /= l.pool
	}
	n.last = make([]float32, model.ahead.inputs)
	n.past = make([][]float32, goesBack)
	for i := range n.past {
		n.past[i] = make([]float32, model.answers+4*model.back.cells)
	}
	return n
}

// Restart forgets everything.
func (n *Net) Restart() {
	for i := range n.layers {
		l := &n.layers[i]
		l.count = 0
		for _, frame := range l.frames {
			clear(frame)
		}
		l.norm.reset()
	}
	n.spectrum.reset()
	n.level.reset()
	n.tuning, n.heard, n.first, n.end = 0, 0, 0, 0
	n.ahead.reset()
}

// Weights says how much the arithmetic counts and how much the Net, where both know something.
func (n *Net) Weights() (arithmetic, net float64) { return n.model.mix.Arithmetic, n.model.mix.Net }

// Sounds is how likely a root has to be, so that a chord sounds at all.
func (n *Net) Sounds() float64 { return n.model.sounds }

// Sure returns the limits of the model for what is sure.
func (n *Net) Sure() Sure { return n.model.sure }

// Tune says how far the music is from 440 Hz, in semitones, until somebody says it again.
func (n *Net) Tune(semitones float64) { n.tuning = semitones }

// Hear takes the next sample. Full scale is 1.
func (n *Net) Hear(sample float32) { n.spectrum.hear(sample, n.take) }

// hear takes the next frame, and moves it to 440 Hz.
func (n *Net) hear(frame *[Bins]float32) {
	thirds := n.tuning * inOctave / 12
	whole := math.Floor(thirds)
	rest := float32(thirds - whole)
	row := n.layers[0].newest()[1:][:Bins]
	for i := range row {
		low := min(max(i+int(whole), 0), Bins-1)
		row[i] = frame[low]*(1-rest) + frame[min(low+1, Bins-1)]*rest
	}
	if !n.model.norms {
		n.level.compress(row)
	}
	n.pass()
}

func (l *layer) newest() []float32 { return l.frames[l.count%3] }

// pass takes the newest frame up through the layers. Each layer needs the frame after
// the one that it makes, so the end of the net is as many frames behind as it has layers.
func (n *Net) pass() {
	for index := range n.layers {
		l := &n.layers[index]
		if l.count++; l.count == 1 {
			return
		}
		l.run(l.out, l.frames[l.count%3], l.frames[(l.count+1)%3], l.frames[(l.count+2)%3])
		if index == layers-1 {
			l.finish(n.last, 0, n.model.norms)
			n.remember()
			return
		}
		l.finish(n.layers[index+1].newest(), 1, n.model.norms)
	}
}

// finish writes the planes with the norm, the pooling, and the SELU, each with some empty bins at
// both ends. The SELU keeps the order of numbers, so it costs less after the pooling.
func (l *layer) finish(out []float32, empty int, norms bool) {
	wide := len(l.out) / l.to
	bins := (wide - 2) / l.pool
	for plane := range l.to {
		in := l.out[plane*wide:][1 : wide-1]
		middle, scale := float32(0), float32(1)
		if norms {
			average, variance := l.norm.hear(plane, in)
			middle, scale = float32(average), float32(1/math.Sqrt(variance+1e-5))
		}
		row := out[plane*(bins+2*empty)+empty:][:bins]
		for i := range row {
			most := in[i*l.pool]
			for _, value := range in[i*l.pool:][:l.pool] {
				most = max(most, value)
			}
			row[i] = bend((most - middle) * scale)
		}
	}
	l.norm.next()
}

// norm measures each plane against its average and its spread in the last frames.
type norm struct {
	frames   int
	count    int
	means    []float32 // a ring of frames rows, with a number for each plane
	squares  []float32
	sums     []float64 // the sum of the means in the ring, and then of the squares
	planes   int
	position int
}

func newNorm(planes, frames int) norm {
	return norm{frames: frames, planes: planes, means: make([]float32, planes*frames), squares: make([]float32, planes*frames), sums: make([]float64, 2*planes)}
}

func (m *norm) reset() {
	m.count, m.position = 0, 0
	clear(m.means)
	clear(m.squares)
	clear(m.sums)
}

// hear adds a plane of the newest frame.
func (m *norm) hear(plane int, values []float32) (average, variance float64) {
	var sum, square float32
	for _, value := range values {
		sum += value
		square += value * value
	}
	at := m.position*m.planes + plane
	mean, spread := sum/float32(len(values)), square/float32(len(values))
	m.sums[plane] += float64(mean) - float64(m.means[at])
	m.sums[m.planes+plane] += float64(spread) - float64(m.squares[at])
	m.means[at], m.squares[at] = mean, spread
	frames := float64(min(m.count+1, m.frames))
	average = m.sums[plane] / frames
	return average, max(m.sums[m.planes+plane]/frames-average*average, 0)
}

// compress brings a frame to the level of the last seconds, and makes loud bins count less.
func (m *norm) compress(frame []float32) {
	_, variance := m.hear(0, frame)
	m.next()
	scale := 3 / (math.Sqrt(variance) + 1e-6)
	for i, value := range frame {
		frame[i] = float32(math.Log1p(float64(value) * scale))
	}
}

func (m *norm) next() {
	m.count++
	m.position = (m.position + 1) % m.frames
}

// remember keeps what both directions need of a frame, and answers from time to time.
func (n *Net) remember() {
	ahead, back := &n.model.ahead, &n.model.back
	ahead.hear(n.last, &n.ahead)
	kept := n.past[n.heard%len(n.past)]
	// Both are the same in each run back, so they're worth keeping.
	copy(kept, n.model.answerConstant)
	multiply(kept[:n.model.answers], n.model.fromAhead, n.ahead.out)
	back.listen(n.last, kept[n.model.answers:])
	n.heard++
}

// Answer goes back from the newest frame. All chances until the next Answer come from this one,
// so what was heard since the last one changes those of the frames before it too. The newest
// frames have few after them, and are less certain.
func (n *Net) Answer() {
	n.back.reset()
	oldest := max(n.heard-len(n.past), 0)
	n.end = n.stepOf(n.heard) // This frame is still to come, so its step isn't complete.
	if n.first = n.stepOf(oldest); oldest > 0 && n.stepOf(oldest-1) == n.first {
		n.first++
	}
	for step := n.first; step < n.end; step++ {
		n.sums[step%stepsKept] = [Chances]float32{}
	}
	for frame := n.heard - 1; frame >= oldest; frame-- {
		kept := n.past[frame%len(n.past)]
		n.model.back.step(kept[n.model.answers:], &n.back)
		if step := n.stepOf(frame); step >= n.first && step < n.end {
			copy(n.logits, kept)
			multiply(n.logits, n.model.fromBack, n.back.out)
			n.count(&n.sums[step%stepsKept])
		}
	}
}

// stepOf returns the tenth of a second whose middle is nearest to a frame. A frame between two
// belongs to the later one.
func (n *Net) stepOf(frame int) int { return (20*n.model.hop*frame + Rate) / (2 * Rate) }

// count adds the answer for a frame to its step.
func (n *Net) count(sum *[Chances]float32) {
	most := slices.Max(n.logits)
	var all float32
	for i, value := range n.logits {
		n.logits[i] = exp(value - most)
		all += n.logits[i]
	}
	if len(n.logits) == fewAnswers {
		for i, value := range n.logits {
			sum[i] += value / all
		}
		return
	}
	kind := func(i, root int) float32 { return n.logits[1+12*i+root] / all }
	for root := range 12 {
		either := (kind(suspendedFourth, root) + kind(suspendedSecond, root)) / 2
		sum[root] += kind(major, root) + kind(augmented, root) + either
		sum[12+root] += kind(minor, root) + kind(diminished, root) + either
	}
	sum[24] += n.logits[0] / all
}

// Chances writes how likely each chord is in a step of the last Answer. The step i is the sound
// around i tenths of a second after the first sample. It returns false for a step that the Answer
// doesn't have, and when weights that make no sense gave no number.
func (n *Net) Chances(step int, out *[Chances]float32) bool {
	if step < n.first || step >= n.end {
		return false
	}
	*out = n.sums[step%stepsKept]
	var all float32
	for _, value := range out {
		all += value
	}
	if !(all > 0) {
		return false
	}
	for i := range out {
		out[i] /= all
	}
	return true
}
