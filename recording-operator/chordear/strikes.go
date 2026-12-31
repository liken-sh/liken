package chordear

import (
	"math"
	"math/cmplx"
)

const (
	// strikeWindow is the sound in which a strike is looked for, and strikeHop how far apart these
	// looks are: a hundredth of a second. strikeLines is how many lines of the spectrum count, up
	// to 4.7 kHz.
	strikeWindow = 512
	strikeHop    = earRate / 100
	strikeLines  = 200

	// A strike is where more of the spectrum grows than in the last half second.
	strikeMore  = 2.0
	strikeLeast = 0.10
	strikeAfter = 3 // looks that have to be over until it's known that none grew more
	strikeApart = 6
	strikeMean  = 50

	// strikeFalls is how much of the loudest line stays from one look to the next, so that the level
	// of an input doesn't matter. It falls by half in 7 s.
	strikeFalls = 0.999
)

// strikes finds the moments at which somebody strikes strings or keys.
type strikes struct {
	fft     *fft
	shape   [strikeWindow]float64
	lines   [3][strikeLines + 2]float64 // the last ones, as logarithms
	grew    [strikeMean]float64
	looks   int
	loudest float64
	last    int // the look of the newest strike
}

func newStrikes() *strikes {
	s := &strikes{fft: newFFT(strikeWindow)}
	for i := range s.shape {
		s.shape[i] = (0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/(strikeWindow-1))) * 4 / strikeWindow
	}
	s.reset()
	return s
}

func (s *strikes) reset() {
	s.looks, s.loudest, s.last = 0, 0, -strikeApart
	s.lines = [3][strikeLines + 2]float64{}
	s.grew = [strikeMean]float64{}
}

// hear looks at the end of the sound in a ring, and says whether there was a strike some looks ago.
func (s *strikes) hear(ring []float32, end int) bool {
	for i := range s.shape {
		s.fft.data[i] = complex(float64(ring[(end-strikeWindow+i+len(ring))%len(ring)])*s.shape[i], 0)
	}
	s.fft.run()
	now, before := &s.lines[s.looks%3], &s.lines[(s.looks+1)%3] // two looks ago
	s.loudest = max(s.loudest*strikeFalls, 1e-4)
	for i := range strikeLines {
		now[i+1] = cmplx.Abs(s.fft.data[i+1])
		s.loudest = max(s.loudest, now[i+1])
	}
	var grew float64
	for i := 1; i <= strikeLines; i++ {
		now[i] = math.Log1p(now[i] / s.loudest * 100)
		grew += max(0, now[i]-max(before[i-1], before[i], before[i+1]))
	}
	s.grew[s.looks%strikeMean] = grew / strikeLines
	s.looks++
	return s.peak()
}

// at is how much grew some looks ago.
func (s *strikes) at(ago int) float64 { return s.grew[(s.looks-1-ago+strikeMean)%strikeMean] }

func (s *strikes) peak() bool {
	at := s.looks - 1 - strikeAfter
	if at < 0 || at-s.last < strikeApart {
		return false
	}
	grew := s.at(strikeAfter)
	for ago := range 2*strikeAfter + 1 {
		if s.at(ago) > grew {
			return false
		}
	}
	var mean float64
	for _, each := range s.grew {
		mean += each / strikeMean
	}
	if grew < strikeLeast+strikeMore*mean {
		return false
	}
	s.last = at
	return true
}
