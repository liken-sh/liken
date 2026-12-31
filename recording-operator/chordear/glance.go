package chordear

import (
	"math"
	"time"
)

const (
	// The first glance is this long after a strike, and there's one more each glanceHop until
	// glances. Before that, the window is too short to tell low notes apart.
	firstGlance = earRate * 18 / 100
	glanceHop   = earRate * 2 / 100
	glances     = 9

	// struckChange is the chance for a glance that the strike began another chord. The sound since
	// then says more than what was there before.
	struckChange = 0.9

	// The filter gets a smaller one in the frame where a new chord is clear, and nearly none in the
	// others, because a string that rings on is no new chord.
	onStrike      = 0.2
	betweenStrike = 0.01

	// A glance has to be this sure of the root, and as many of them one after the other, before
	// anybody reads it.
	glanceRoot  = 0.7
	glanceAgain = 2

	// glanceLasts is how long a glance counts against the chord that the filter still has.
	glanceLasts = 900 * time.Millisecond

	// earlier is how long before a strike the filter can put the beginning of the same chord.
	earlier = 150 * time.Millisecond

	// provesAfter is how many frames after a strike the filter says whether a glance was right. In a
	// band, a drum or a voice is often what was struck, so strikes count only while provesEnough
	// of the last glances with a new root came true. proofs is how many those are, more or less, and
	// beganWith the share of them that is right at the start.
	provesAfter  = 12
	provesEnough = 0.7
	proofs       = 10
	beganWith    = 0.9
)

// glance names a chord from the sound since a strike alone. The filter needs some more frames
// until it believes in a change, because it doesn't know when one came.
type glance struct {
	window *window
	shapes [glances][]float64
	struck int64 // the sample of the newest strike
	next   int   // the next look
	frame  int   // the last frame before the strike
	likely [states]float64
	fits   [chords]float64

	chord int
	same  int

	// What the last glance that was sure enough said, and when its strike was. It stays while the
	// next strike is looked at.
	known bool
	seen  stretch
	began int64

	claimed      [4]claim // the last changes that a glance saw, until the filter has judged them
	claims       int
	right, count float64
}

// claim is another root that a glance found.
type claim struct {
	root, frame int
	open        bool
}

// newGlance returns one that looks through a copy of a long window, with other shapes.
func newGlance(long *window) *glance {
	through := *long
	g := &glance{window: &through}
	for look := range g.shapes {
		size := firstGlance + look*glanceHop
		shape := make([]float64, size)
		for i := range shape {
			shape[i] = (0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(size-1))) * 2 / float64(size)
		}
		g.shapes[look] = shape
	}
	g.reset()
	return g
}

func (g *glance) reset() {
	g.next, g.known = glances, false
	g.claimed = [4]claim{}
	g.right, g.count = beganWith*proofs/2, proofs/2
}

// believed says whether the last glances came true.
func (g *glance) believed() bool { return g.right >= provesEnough*g.count }

// claim keeps a change until the filter can say whether it was one.
func (g *glance) claim(root, frame int) {
	last := &g.claimed[(g.claims+3)%4]
	if last.open && last.frame == frame {
		last.root = root
		return
	}
	g.claimed[g.claims%4] = claim{root, frame, true}
	g.claims++
}

// prove compares the claims with what the filter thinks now.
func (g *glance) prove(names *timeline) {
	for i := range g.claimed {
		c := &g.claimed[i]
		if !c.open || names.count-c.frame <= provesAfter {
			continue
		}
		c.open = false
		g.count = g.count*(1-1.0/proofs) + 1
		g.right *= 1 - 1.0/proofs
		if names.last[(c.frame+provesAfter/2)%len(names.last)].chord%12 == c.root {
			g.right++
		}
	}
}

// strike begins again with a sample.
func (g *glance) strike(sample int64, frame int) {
	g.struck, g.frame, g.next, g.same = sample, frame, 0, 0
}

// due says whether it's time for the next look.
func (g *glance) due(sample int64) bool {
	return g.next < glances && sample-g.struck >= int64(firstGlance+g.next*glanceHop)
}

// look names the chord of the sound since the strike.
func (e *Ear) look() {
	g := e.glance
	shape := g.shapes[g.next]
	g.next++
	var raw, tuned, clear [bins]float64
	g.window.shape = shape
	g.window.measure(e.ring[:], e.at, &raw, 0, bins)
	retune(&raw, &tuned, e.tuning.now())
	whiten(&tuned, &clear)
	var heard [numbers]float64
	e.fitter.fit(&clear, &heard)
	e.alone.struck(&e.fitter.classes)
	scoreWith(&learned, &heard, &g.fits)
	e.filter.expect(g.frame, struckChange, &g.fits, &g.likely)
	best := 0
	for chord := range chords {
		if g.likely[chord] > g.likely[best] {
			best = chord
		}
	}
	root := g.likely[best%12] + g.likely[best%12+12]
	if best%12 != g.chord%12 || root < glanceRoot {
		g.same = 0
	}
	g.chord = best
	if root < glanceRoot || e.alone.now() {
		return
	}
	if g.same++; g.same < glanceAgain {
		return
	}
	g.known, g.began = true, g.struck
	g.seen = stretch{chord: best, end: 1, root: root, name: g.likely[best]}
	if last := e.names.now.count - 1; last >= 0 && e.names.now.at(last).chord != noChord && e.names.now.at(last).chord%12 != best%12 {
		g.claim(best%12, g.frame+1)
	}
}
