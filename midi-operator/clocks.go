package main

// How the node follows the clocks of its machine. A clock sends 24 ticks
// in each quarter note, and none of them reaches the API server. The node
// writes the status of a MidiClock only when the clock starts, stops, or
// changes its tempo or its meter.
//
// The kernel carries a clock to its followers, so a clock runs on without
// this program.

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/midi-operator/sequencer"
)

// clocks has the clocks that a program sends on this machine. A pass of
// the router says who hears each one, and followClocks reads the ticks.
// The lock is only held for a moment, so a pass delays no tick.
type clocks struct {
	mu sync.Mutex
	// followed has each clock by the name of its MidiClock.
	followed map[string]*followed
}

type followed struct {
	beat
	hearers
}

// hearers is what a pass knows about a clock.
type hearers struct {
	// sender is the cable of the program that sends the clock.
	sender sequencer.Address
	sent   bool
	// followers has the ports that hear the clock.
	followers []sequencer.Address
	players   []player
	// muting is true when a Sequencer waits for the next bar.
	muting bool
}

// player is a Sequencer that follows a clock.
type player struct {
	cable sequencer.Address
	// selections has the messages that select its pattern and its form.
	selections []selectionMessage
	// plays has the instruments that its cable feeds.
	plays []sequencer.Address
}

func (c *clocks) running(name string) (runs, known bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	clock, known := c.followed[name]
	return known && clock.running, known
}

// play reports whether a Sequencer plays the port on a clock that runs.
func (c *clocks) play(at sequencer.Address) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, each := range c.followed {
		if each.running && slices.ContainsFunc(each.players, func(p player) bool { return slices.Contains(p.plays, at) }) {
			return true
		}
	}
	return false
}

// listen connects the router's own clock port to each program that sends
// a clock, and notes who hears it. The caller holds mu of the node.
func (n *node) listen(now *routed) error {
	if !now.programs.knowsClocks {
		// The status says whether a clock runs, and the pass that can read
		// it starts here.
		return nil
	}
	next := map[string]*followed{}
	var problems []error
	for _, declared := range now.programs.clocks {
		hears := now.hearers(declared.Metadata.Name, n.machine, n.mutes)
		if hears.sent {
			// A card that returned has its old address and no connection.
			if err := n.router.Connect(hears.sender, n.router.ClockPort()); err != nil {
				problems = append(problems, fmt.Errorf("listening to the MidiClock %q: %w", declared.Metadata.Name, err))
			}
		}
		next[declared.Metadata.Name] = &followed{hearers: hears, beat: beat{
			// After a restart, the clock runs on, and its ticks prove it.
			running: hears.sent && declared.Status.Running, last: time.Now(),
			tempo: declared.Status.QuarterNotesPerMinute, meter: declared.Status.meter,
		}}
	}

	n.clocks.mu.Lock()
	before := n.clocks.followed
	for name, clock := range next {
		if known := before[name]; known != nil {
			clock.beat = known.beat
			if known.sender != clock.sender || known.sent != clock.sent {
				clock.stop()
			}
		}
	}
	n.clocks.followed = next
	n.clocks.mu.Unlock()
	n.clocksChanged.signal()

	for _, known := range before {
		if known.sent && !slices.ContainsFunc(slices.Collect(maps.Values(next)), func(f *followed) bool { return f.sent && f.sender == known.sender }) {
			if err := n.router.Disconnect(known.sender, n.router.ClockPort()); err != nil {
				problems = append(problems, fmt.Errorf("leaving a clock: %w", err))
			}
		}
	}
	return errors.Join(problems...)
}

func (r *routed) hearers(clock, machine string, mutes map[string]bool) hearers {
	cable, held := r.wired.senders[clockPort(machine, clock, source)]
	at, there := r.found.ends[source][cable]
	h := hearers{sender: at, sent: held && there}
	if h.sent {
		h.followers = r.fedBy(cable)
	}
	for _, each := range r.programs.sequencers {
		if each.Spec.Clock != clock {
			continue
		}
		name := each.port(machine)
		h.muting = h.muting || mutes[name] != each.Spec.Muted
		cable, held := r.wired.readers[name]
		if at, there := r.found.ends[destination][cable]; held && there {
			h.players = append(h.players, player{at, each.selections(), r.fedBy(r.wired.senders[name])})
		}
	}
	return h
}

// fedBy returns the ports that a cable feeds.
func (r *routed) fedBy(cable end) []sequencer.Address {
	var fed []sequencer.Address
	for _, l := range sorted(r.links) {
		if l.from == cable {
			fed = append(fed, r.found.ends[destination][l.to])
		}
	}
	return fed
}

// followClocks reads the ticks until ctx ends or the router closes. It
// never waits for the API server.
func (n *node) followClocks(ctx context.Context) {
	// One timer serves every tick. It's set again only when it has fired,
	// because a clock sends some 50 ticks a second.
	var silence <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case tick, open := <-n.router.Ticks():
			if !open {
				return
			}
			n.hear(ctx, tick)
		case <-silence:
			silence = nil
			// A tick can wait here while a pass changes the router, and its
			// clock isn't gone.
			for len(n.router.Ticks()) > 0 && ctx.Err() == nil {
				n.hear(ctx, <-n.router.Ticks())
			}
			n.endGone(ctx)
		case <-n.clocksChanged:
		}
		if left, runs := n.clocks.left(); silence == nil && runs {
			silence = time.After(left)
		}
	}
}

// left returns the time until a running clock may count as gone.
func (c *clocks) left() (time.Duration, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	left, runs := clockGone+longestTick, false
	for _, each := range c.followed {
		if each.running {
			left, runs = min(left, time.Until(each.due())), true
		}
	}
	return max(left, time.Millisecond), runs
}

func (n *node) hear(ctx context.Context, tick sequencer.Tick) {
	n.clocks.mu.Lock()
	var name string
	var told news
	var hears hearers
	for each, clock := range n.clocks.followed {
		if clock.sent && clock.sender == tick.From {
			name, told, hears = each, clock.receive(tick.Data, tick.At), clock.hearers
		}
	}
	n.clocks.mu.Unlock()
	if told.changed {
		n.wake.signal()
	}
	if told.bar && hears.muting {
		// The first note of the bar comes after the next tick, so this is
		// the moment to mute and unmute. A pass publishes the change.
		if _, err := n.route(ctx, name); err != nil {
			n.report(err.Error())
		}
		n.wake.signal()
	}
	if told.middle {
		// A program can miss the change of its pattern or its form, such as one
		// that just started. So each bar repeats it, far from both of its lines.
		for _, each := range hears.players {
			for _, selected := range each.selections {
				n.tell(ctx, each.cable, selected.message)
			}
		}
	}
}

// endGone sends Stop to the followers of a clock whose program ended
// without one. A follower may play until it hears it.
func (n *node) endGone(ctx context.Context) {
	n.clocks.mu.Lock()
	var followers []sequencer.Address
	for _, each := range n.clocks.followed {
		if each.gone(time.Now()) {
			followers = append(followers, each.followers...)
			defer n.wake.signal()
		}
	}
	n.clocks.mu.Unlock()
	for _, at := range followers {
		n.tell(ctx, at, []byte{clockStop})
	}
}

func (n *node) tell(ctx context.Context, at sequencer.Address, message []byte) {
	if err := n.router.Send(ctx, at, message); err != nil && !errors.Is(err, sequencer.ErrPortGone) && ctx.Err() == nil {
		n.report(err.Error())
	}
}

// publishClocks writes what changed since the last write.
func (n *node) publishClocks(ctx context.Context, here programs) error {
	if !here.currentClocks {
		return nil // The version of each one can be old.
	}
	var problems []error
	declared := here.clocks
	for index := range declared {
		if ctx.Err() != nil {
			break
		}
		name := declared[index].Metadata.Name
		n.clocks.mu.Lock()
		var now followed
		if known := n.clocks.followed[name]; known != nil {
			now = *known
		}
		n.clocks.mu.Unlock()
		_, err := patchStatus(n.client, n.clockWritten, nodeManager, clockPath(name), &declared[index], func(c *midiClock) bool {
			heard := c.Status
			heard.Running, heard.QuarterNotesPerMinute, heard.meter, heard.Followers = now.running, now.tempo, now.meter, len(now.followers)
			// The matcher can have moved the clock to another machine.
			changed := c.Status.Node == n.machine && (heard.Running != c.Status.Running || heard.QuarterNotesPerMinute != c.Status.QuarterNotesPerMinute ||
				heard.meter != c.Status.meter || heard.Followers != c.Status.Followers)
			if changed {
				c.Status = heard
			}
			return changed
		})
		if err != nil && !errors.Is(err, apiclient.ErrNotFound) {
			problems = append(problems, fmt.Errorf("writing the status of the MidiClock %q: %w", name, err))
		}
	}
	return errors.Join(problems...)
}
