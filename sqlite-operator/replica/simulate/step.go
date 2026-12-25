package simulate

import "slices"

// Step is one step of a history. Every choice is in it, so a history needs no
// random numbers when it runs. A and B mean what the step makes of them.
type Step struct {
	Kind string `json:"kind"`
	Node int    `json:"node"`
	A    int    `json:"a,omitempty"`
	B    int    `json:"b,omitempty"`
}

// random is splitmix64, so a seed means the same history on every release of
// Go.
type random uint64

func (r *random) next() uint64 {
	*r += 0x9E3779B97F4A7C15
	z := uint64(*r)
	z = (z ^ z>>30) * 0xBF58476D1CE4E5B9
	z = (z ^ z>>27) * 0x94D049BB133111EB
	return z ^ z>>31
}

func (r *random) n(n int) int { return int(r.next() % uint64(n)) }

type weighted struct {
	kind   string
	weight int
}

// ordinary steps are in every history.
var ordinary = []weighted{
	{"write", 14}, {"delete", 3}, {"race", 4}, {"answer", 1}, {"deliver", 50}, {"wake", 10},
	{"wait", 7}, {"ask", 4}, {"compare", 5}, {"catchup", 4}, {"rest", 3}, {"time", 5}, {"follow", 3}, {"report", 4},
}

// faults are off in some histories and frequent in others (swarm testing). A
// history with every fault at once hides what two of them do together.
var faults = []string{
	"drop", "repeat", "cut", "heal", "disconnect", "connect", "overflow",
	"kill", "power", "wipe", "image", "restore", "rewind", "unnoticed", "lie", "flip",
	"scrub", "migrate", "days", "retire", "full", "cancel", "setback", "lock", "early", "die", "mislay",
}

// metadataFaults damage what the agent keeps about a row, and not only the
// row. A program that writes on top of such damage takes it over, so the
// oracle has to excuse more. They are in one seed of five, and every check is
// without an excuse in the others.
var metadataFaults = []string{"garble", "misplace", "disagree", "spoil", "missite", "stray"}

func damaged(seed uint64) bool { return seed%5 == 4 }

// late reports whether the object of a durable copy comes late in a history.
func late(seed uint64) bool { return seed%5 == 1 }

// Generate makes the history of a seed.
func Generate(seed uint64, steps int) []Step {
	r := random(seed)
	history := make([]Step, 0, steps+Nodes)
	for i := range Nodes {
		history = append(history, Step{Kind: "skew", Node: i, A: r.n(len(skews))})
	}
	kinds := slices.Clone(ordinary)
	for _, f := range faults {
		kinds = append(kinds, weighted{f, []int{0, 0, 1, 2, 6}[r.n(5)]})
	}
	switch {
	case damaged(seed):
		for _, f := range metadataFaults {
			kinds = append(kinds, weighted{f, []int{0, 1, 2, 6}[r.n(4)]})
		}
		kinds = append(kinds, weighted{"lose", 3}, weighted{"lose newest", 4}, weighted{"astray", 4})
	case seed%10 == 3:
		history[0] = Step{Kind: "shape"}
		kinds = append(kinds, weighted{"turns", 6})
	}
	if seed%10 == 2 {
		kinds = append(kinds, weighted{"slow", 4})
	}
	if seed%10 == 7 {
		kinds = append(kinds, weighted{"quiet", 6})
	}
	if late(seed) {
		history[0] = Step{Kind: "late", Node: r.n(Durable), A: r.n(2)}
		kinds = append(kinds, weighted{"register", 2})
	}
	if r.n(60) == 0 { // rarely, because these histories are slow
		kinds = append(kinds, weighted{"large", 10})
	}
	total := 0
	for _, k := range kinds {
		total += k.weight
	}
	for len(history) < cap(history) {
		x := r.n(total)
		for _, k := range kinds {
			if x -= k.weight; x < 0 {
				history = append(history, Step{Kind: k.kind, Node: r.n(Nodes), A: r.n(1 << 12), B: r.n(1 << 12)})
				break
			}
		}
	}
	if seed%10 == 6 {
		history = append(history, Step{Kind: "steady", Node: r.n(Nodes), A: r.n(1 << 12)})
	}
	if seed%4 == 3 {
		history = append(history, Step{Kind: "busy", A: int(seed / 4 % 2)})
	}
	if seed%20 == 1 {
		history = append(history, Step{Kind: "import", Node: r.n(Nodes), A: r.n(1 << 12), B: r.n(1 << 12)})
	}
	return history
}

// Shrink removes steps while the history still fails in the same way.
func Shrink(history []Step, newDisk func() (Disk, error)) []Step {
	return ShrinkWithout("", history, newDisk)
}

// ShrinkWithout is Shrink for RunWithout.
func ShrinkWithout(reason string, history []Step, newDisk func() (Disk, error)) []Step {
	kind := RunWithout(reason, history, newDisk, nil).Kind()
	for size := len(history) / 2; size >= 1; {
		removed := false
		for i := 0; i+size <= len(history); {
			try := slices.Concat(history[:i], history[i+size:])
			if RunWithout(reason, try, newDisk, nil).Kind() == kind {
				history, removed = try, true
			} else {
				i += size
			}
		}
		if size > 1 || !removed {
			size /= 2
		}
	}
	return history
}
