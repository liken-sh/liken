package main

import (
	"maps"
	"slices"
	"time"
)

// A link to a machine that lost its power looks up for half a minute, and a copy that
// somebody deletes then can be the last one that a program reaches. So a copy does not
// go because of what its peers said before. It asks each durable peer to compare, and
// goes when spec.durable.copies of them have finished a comparison that began after the
// question, gave them everything, and have everything of the copy. Rows of theirs that wait
// here for a schema do not matter. A peer that is linked and
// does not answer counts as one that is away: it proves nothing, and it holds nothing up.
//
// When too few answer, the object comes back. SafeToRemove is False then, and names the
// nodes, until enough of them have compared since the question. Only then does the
// operator delete the object again, and the copy asks again. So that a node which answers
// now and then does not make this go round and round, there is a pause between two
// questions in vain. It doubles each time, and ends when a link to a durable node changes.

// waitingForAnswers is a reason of a false SafeToRemove. Its message names the nodes.
const waitingForAnswers = "WaitingForAnswers"

// inVainLongest is the longest pause between two questions in vain.
const inVainLongest = time.Hour

// answersFresh is how old the last answer can be when the copy goes. Something on the node
// can hold the copy up after the answers, such as a damaged file that has to be read, and
// the peers can lose their power meanwhile. Then the copy asks once more.
const answersFresh = 5 * time.Second

// answers is what the durable peers said since the last question.
type answers struct {
	copies int       // how many the Database needs
	enough bool      // that many have answered
	held   bool      // these have everything of the copy
	waits  []string  // the ones that have not answered
	last   time.Time // when the last answer came
}

// askRemoval begins a comparison with each linked durable peer.
func (l *live) askRemoval() error {
	l.removalAsked = l.clock.now()
	for peer, k := range l.linked {
		if !k.durable {
			continue
		}
		if err := l.compare(peer); err != nil {
			return err
		}
	}
	return nil
}

func (l *live) removalAnswers() (a answers, err error) {
	a.copies = l.wants.facts.Copies
	answered := map[string]bool{}
	for peer, durable := range l.wants.facts.Peers {
		if !durable {
			continue
		}
		c := l.compared[peer]
		if _, linked := l.linked[peer]; linked && c.given && c.begun > l.removalAsked {
			answered[peer] = true
			if c.at.After(a.last) {
				a.last = c.at
			}
		} else {
			a.waits = append(a.waits, peer)
		}
	}
	slices.Sort(a.waits)
	if a.enough = len(answered) >= a.copies; a.enough {
		a.held, err = l.copy.HeldBy(func(peer string) bool { return answered[peer] })
	}
	return a, err
}

// inVain are the questions without enough answers, one after the other. The lock of the
// agent guards it.
type inVain struct {
	times int
	until time.Time         // the next question waits until then
	links map[string]uint64 // the durable peers and their links at that time
}

// askedInVain begins the pause before the next question. It needs the lock.
func (a *nodeAgent) askedInVain(d *database) {
	links := a.durableLinks(d)
	if !d.facts.Unwanted || !maps.Equal(links, d.inVain.links) {
		d.inVain = inVain{links: links}
	}
	pause := min(a.cfg.Pace.Decide<<min(d.inVain.times, 10), inVainLongest)
	d.inVain.times++
	d.inVain.until = time.Now().Add(pause)
	time.AfterFunc(pause, func() { nudge(d.publish) })
}

// asksAgainAt is when the pause ends, or zero when there is none.
func (d *database) asksAgainAt() time.Time {
	a := d.agent
	a.mu.Lock()
	defer a.mu.Unlock()
	if !time.Now().Before(d.inVain.until) || !maps.Equal(a.durableLinks(d), d.inVain.links) {
		return time.Time{}
	}
	return d.inVain.until
}

// durableLinks has the link of each durable peer, or 0 for one that is away.
func (a *nodeAgent) durableLinks(d *database) map[string]uint64 {
	links := map[string]uint64{}
	for name, durable := range d.facts.Peers {
		if !durable {
			continue
		}
		links[name] = 0
		if n := a.others[name]; n != nil {
			if h, has := n.holds[d.uid]; n.up && n.told && has && !h.Closed {
				links[name] = max(n.link, n.since[d.uid])
			}
		}
	}
	return links
}
