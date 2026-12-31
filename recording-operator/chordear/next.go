package chordear

import (
	"math"
	"time"
)

const (
	// A song repeats itself. farthest is how many frames back the Ear looks for the same chords,
	// 100 s. nearest keeps a chord that lasts from looking like a repeat of itself.
	farthest = 1000
	nearest  = 2 * lookBack

	// fitMemory is how much of an old fit stays after a frame, about 10 s of it. A frame with
	// another chord costs more than one with the same chord gives, because a repeat that is
	// right has few of them.
	fitMemory  = 0.99
	otherCosts = 1.6
	perFrame   = 0.2

	// fitsAtLeast is the fit from which a distance has a vote. The votes grow with the fit.
	fitsAtLeast = 2
	fitsAtMost  = 14
	voteGrows   = 0.5

	// theory is how many votes the usual chords of the key have.
	theory = 30

	// What a guess needs before it's sure: a clear repeat, nearly all votes, and guesses before
	// it that came true. trackMemory is how much a guess counts after the next one, and doubt is
	// as many wrong guesses at the beginning.
	sureFit     = 4
	sureVotes   = 0.9
	sureTrack   = 0.6
	trackMemory = 0.85
	sureTimes   = 2
	doubt       = 1.5
)

// place is a frame that's final, with its chord and how likely its root and its name were.
type place struct {
	chord      int
	root, name float64
	stretch    int // in the history
}

// guesser looks for the place in the past that is like now, to say what comes next.
type guesser struct {
	count int
	ring  [2 * farthest]place
	fit   [farthest + 1]float64 // of each distance back

	hits, tries float64 // of the guesses before
	saidFor     int     // the chord in the history after which said was to come
	said        int

	votes [states]float64
	times [chords]int       // how many times the past agrees
	ahead [farthest + 1]int // for each distance with a vote: which chord, and in how many frames
	then  [farthest + 1]int

	// The guess, for the time after the last chord.
	known bool
	next  int
	at    int // its frame
	sure  bool
}

func (g *guesser) reset() {
	g.count, g.saidFor, g.known = 0, -1, false
	g.hits, g.tries = 0, doubt
	clear(g.fit[:])
}

func (g *guesser) frame(i int) *place { return &g.ring[i%len(g.ring)] }

// hear takes the next final frame and says how well each distance fits now.
func (g *guesser) hear(now place) {
	*g.frame(g.count) = now
	for back := nearest; back <= min(g.count, farthest); back++ {
		then := g.frame(g.count - back)
		var same float64
		if then.chord == now.chord {
			same = then.name * now.name / 2
		}
		if then.chord < chords && now.chord < chords && then.chord%12 == now.chord%12 {
			same += then.root * now.root / 2
		}
		g.fit[back] = max(0, g.fit[back]*fitMemory+(same-(1-same)*otherCosts)*perFrame)
	}
	g.count++
}

// rename follows a slip, whose frames went to the chord before it.
func (g *guesser) rename(stretch int) {
	for i := g.count - 1; i >= 0 && g.frame(i).stretch > stretch; i-- {
		g.frame(i).stretch = stretch
	}
}

// guess says what comes after the last chord of heard, whose last frame is frame. settled are
// the chords that are final, and usually is how often each chord follows in this key.
func (g *guesser) guess(heard, settled *history, frame int, usually *[chords]float64) {
	g.known = false
	if heard.count == heard.first() {
		return
	}
	now := heard.at(heard.count - 1)
	if now.chord == noChord {
		return
	}
	g.check(heard)
	g.votes = [states]float64{}
	open := frame - (g.count - 1)
	var all, best float64
	g.times = [chords]int{}
	last := -1
	for back := nearest; back <= min(g.count-1, farthest); back++ {
		g.then[back] = -1
		at := g.count - 1 - back + open
		if g.fit[back] < fitsAtLeast || at >= g.count {
			continue
		}
		like := g.frame(at)
		if like.chord != now.chord || like.stretch+1 >= settled.count || like.stretch < settled.first() {
			continue
		}
		// In the past, its end is known, and the chord that came then. Another third on the same
		// root is no other chord for a player, and often a slip.
		then := like.stretch + 1
		for then < settled.count-1 && settled.at(then).chord%12 == now.chord%12 && settled.at(then).chord < chords {
			then++
		}
		over, next := settled.at(then).first, settled.at(then).chord
		if next%12 == now.chord%12 && next < chords || over <= at {
			continue
		}
		weight := math.Exp(voteGrows*min(g.fit[back], fitsAtMost)) - 1
		g.then[back], g.ahead[back] = next, over-at
		g.votes[next] += weight
		all += weight
		if like.stretch != last && next < chords {
			g.times[next]++
			last = like.stretch
		}
		best = max(best, g.fit[back])
	}
	most, votes := 0, 0.0
	for chord := range chords {
		if sum := g.votes[chord] + theory*usually[chord]; chord%12 != now.chord%12 && sum > votes {
			most, votes = chord, sum
		}
	}
	all += theory
	g.known, g.next = true, most
	g.at = frame + g.wait(most, now.frames())
	track := g.hits / g.tries
	g.sure = best >= sureFit && votes/all >= sureVotes && track >= sureTrack && g.times[most] >= sureTimes
	if heard.count-1 != g.saidFor && now.frames() > shortest {
		g.saidFor, g.said = heard.count-1, most
	}
}

// check compares the guess before with the chord that came.
func (g *guesser) check(heard *history) {
	last := heard.count - 1
	if now := heard.at(last); last == g.saidFor+1 && g.saidFor >= 0 && now.frames() > shortest {
		g.hits *= trackMemory
		g.tries = g.tries*trackMemory + 1
		if g.said == now.chord {
			g.hits++
		}
	}
}

// wait is in how many frames the chord comes: the middle one of the votes for it, or as long as
// a chord lasts often when nobody voted.
func (g *guesser) wait(next, lasted int) int {
	if g.votes[next] == 0 {
		return max(1, 20-lasted)
	}
	// Half of the votes come before the middle one. The frames ahead are few, so it counts up.
	for in := 0; ; in++ {
		var sum float64
		for back := nearest; back <= min(g.count-1, farthest); back++ {
			if g.then[back] == next && g.ahead[back] <= in {
				sum += math.Exp(voteGrows*min(g.fit[back], fitsAtMost)) - 1
			}
		}
		if sum*2 >= g.votes[next]*(1-1e-9) {
			return max(1, in)
		}
	}
}

// heard is the guess for a State. With a clock, a chord comes on a beat.
func (g *guesser) heard(clock *beats) Heard {
	s := stretch{chord: g.next, first: g.at, end: g.at + 1}
	h := s.named()
	h.Sure, h.To = g.sure, 0
	h.From = clock.nearest(h.From)
	return h
}

// lateBy keeps a guess in the future of a place: a chord that is late comes next, not before.
const lateBy = 100 * time.Millisecond
