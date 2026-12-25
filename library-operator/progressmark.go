package main

// The progress role's half of a mark. A person at the media browser marks
// a title watched or clears its progress, and the browser publishes the
// mark retained on its own topic. The mark must survive a progress role
// that is down when the person presses, and retention is how it survives:
// the broker delivers it when the role subscribes again.
//
// The role writes each mark as one whole row, the way it writes an outside
// play, and the row is the mark's own, named after it. A mark that lists
// several episodes, which Pick up here publishes, writes one such row for
// each episode, watched or cleared as the entry states. A mark delivered
// again finds its rows already recorded at its time and writes nothing, so
// a redelivery never changes a row that stands.
//
// Something must clear each retained mark, or the broker holds every mark
// ever pressed. The role clears a mark once it has recorded it and the
// retention has run from the press. The retention is longer than a
// restart of the jellyfin role, which reads the same message to send the
// mark to Jellyfin, so that role reads a mark it missed while it was down.

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

// How long the broker keeps a mark after the press.
const markRetention = 24 * time.Hour

// How long the role waits to clear a message again when its agent has no
// peer alive. The timer reads the members table again, which is a read
// on a timer, because no event source exists: the role holds no
// subscription to its agent, and the agent's members table is its own
// bookkeeping, not a replicated table that a subscription or an update
// stream of the agent's API can follow.
const markPeerWait = time.Minute

// recordMark writes one mark as its rows and schedules its clear. An empty
// payload is the clear itself, which records nothing.
//
// A payload that reads as no mark is cleared at once, because nothing will
// ever record it and the broker would hold it for good. A mark the store
// refused stays on the broker, and the next subscription delivers it again.
func (p *progress) recordMark(ctx context.Context, name string, payload []byte) {
	if len(payload) == 0 {
		return
	}
	topic := playMarkTopic(p.topicBase, p.namespace, name)
	mark := titleMark{}
	if err := json.Unmarshal(payload, &mark); err != nil {
		p.logf("the mark %s reads as no mark, and the role cleared it: %v", name, err)
		p.answer(topic, nil)
		return
	}
	if unknown, found := mark.unknownMark(); found {
		p.logf("the mark %s names %q, which is neither %s nor %s, and the role cleared it",
			name, unknown, markWatched, markCleared)
		p.answer(topic, nil)
		return
	}

	// A mark is a row with no Play behind it, so it is ended at the press.
	// The browser reads an ended row as a play that stopped, and never as
	// one in flight. A list writes its rows one at a time, and a row that
	// fails leaves the mark on the broker: the next delivery writes the
	// rows that are missing, and recordOutside leaves the ones that stand.
	works := mark.works(name)
	var made writeMade
	written := map[string]bool{}
	for _, work := range works {
		one, err := p.store.writeOutside(ctx, work.row, mark.outside(work))
		if err != nil {
			p.logf("could not record the mark %s: %v", work.row, err)
			return
		}
		written[work.row] = one.changed()
		made = made.and(one)
	}
	if err := p.markUntilDurable(ctx, mark, works, written, made); err != nil {
		p.logf("kept the mark %s, because its rows may not be on another machine yet: %v", name, err)
		return
	}
	pressed := time.Unix(mark.At, 0).UTC().Format(time.RFC3339)
	switch {
	case len(mark.Episodes) > 0:
		first, last := works[0], works[len(works)-1]
		watched := countWatched(works)
		p.logf("recorded the mark %s on %d episodes, %d watched and %d cleared, s%de%d to s%de%d, for %d people, pressed at %s",
			name, len(works), watched, len(works)-watched, first.season, first.episode, last.season, last.episode,
			len(mark.People), pressed)
	default:
		p.logf("recorded the mark %s as %s at %d of %d for %d people, pressed at %s",
			name, mark.Mark, mark.Position, mark.Duration, len(mark.People), pressed)
	}

	wait := markClearIn(mark.At, time.Now())
	if wait == 0 {
		p.clearRecorded("mark "+name, topic)
		return
	}
	// The timer is a clock: the retention of one mark. A role that restarts
	// before it fires reads the mark back on its next subscription and
	// schedules the clear again from the same press.
	time.AfterFunc(wait, func() { p.clearRecorded("mark "+name, topic) })
}

// markUntilDurable waits until the rows of a mark are safe on another
// machine. written says which of them this delivery wrote.
func (p *progress) markUntilDurable(ctx context.Context, mark titleMark, works []markedWork, written map[string]bool, made writeMade) error {
	return p.store.untilDurable(ctx, made, rewrite{
		again: func(ctx context.Context, named []storeRow) (writeMade, error) {
			var made writeMade
			for _, work := range works {
				one, err := p.store.rewriteOutside(ctx, work.row, mark.outside(work), written[work.row],
					slices.DeleteFunc(slices.Clone(named), func(row storeRow) bool { return !row.isOfPlay(work.row) }))
				if err != nil {
					return made, err
				}
				made = made.and(one)
			}
			return made, nil
		},
		own: func(named storeRow) bool {
			return slices.ContainsFunc(works, func(work markedWork) bool { return named.isOfPlay(work.row) })
		},
	})
}

// clearRecorded clears the message of a recorded mark, or of a recorded
// recommendation, only while the agent has a peer alive, in a store of two
// or more copies. What the role records while gossip is down is on this
// copy's disk alone, and the retained message on the broker is then its
// only other copy, so the role keeps it until a peer can receive the rows.
// A store of one copy has no such peer, so the role clears the message at
// once. held is the kind of the message and its name, for the log.
func (p *progress) clearRecorded(held, topic string) {
	if p.copies > 1 {
		ctx, done := context.WithTimeout(context.Background(), progressAnswerWait)
		alive, err := p.store.peersAlive(ctx)
		done()
		if err != nil || !alive {
			p.logHeld(held, err)
			time.AfterFunc(markPeerWait, func() { p.clearRecorded(held, topic) })
			return
		}
	}
	p.heldMutex.Lock()
	delete(p.heldMessages, held)
	p.heldMutex.Unlock()
	p.answer(topic, nil)
}

// logHeld logs that the role keeps the message, once per message.
func (p *progress) logHeld(held string, err error) {
	p.heldMutex.Lock()
	if p.heldMessages == nil {
		p.heldMessages = map[string]bool{}
	}
	logged := p.heldMessages[held]
	p.heldMessages[held] = true
	p.heldMutex.Unlock()
	if logged {
		return
	}
	if err != nil {
		p.logf("kept the %s, because the members of the progress store could not be read: %v", held, err)
		return
	}
	p.logf("kept the %s until a peer of the progress store is alive", held)
}

// markClearIn is how long a mark pressed at this Unix time stays on the
// broker from now: the retention less the time since the press, and none
// once the retention has run.
func markClearIn(at int64, now time.Time) time.Duration {
	return max(time.Unix(at, 0).Add(markRetention).Sub(now), 0)
}

// One row a mark writes: the row's name in the store, which of the two
// marks it is, and the work's numbers and positions.
type markedWork struct {
	row                string
	mark               string
	season, episode    int
	position, duration int
}

// works lists the rows one mark writes. A mark on one work is one row under
// the mark's own name. A list is one row for each episode, named after the
// mark and the episode's numbers, with the entry's own mark, or the
// message's where the entry states none.
//
// Every row of a list is recorded at the same press, and the thread rule
// breaks a tie in recorded time on the row's name. The numbers take four
// digits each, so the names sort in series order. A cleared row stands at
// position 0, which the thread rule reads as not started, so its name adds
// "cleared" before the numbers and sorts before every watched row. The
// thread stands on the last watched episode of the list, and never on a
// later episode the press cleared.
func (m titleMark) works(name string) []markedWork {
	if len(m.Episodes) == 0 {
		return []markedWork{{row: name, mark: m.Mark, season: m.Season, episode: m.Episode,
			position: m.Position, duration: m.Duration}}
	}
	works := make([]markedWork, len(m.Episodes))
	for at, episode := range m.Episodes {
		mark := cmp.Or(episode.Mark, m.Mark)
		row := fmt.Sprintf("%s-s%04de%04d", name, episode.Season, episode.Episode)
		if mark == markCleared {
			row = fmt.Sprintf("%s-cleared-s%04de%04d", name, episode.Season, episode.Episode)
		}
		works[at] = markedWork{
			row:      row,
			mark:     mark,
			season:   episode.Season,
			episode:  episode.Episode,
			position: episode.Position,
			duration: episode.Duration,
		}
	}
	return works
}

// outside is the message of one row that the mark writes.
func (m titleMark) outside(work markedWork) outsidePlay {
	return outsidePlay{
		PositionVersion: m.PositionVersion, Player: m.Player,
		People:   m.People,
		Aliases:  m.Aliases,
		Season:   work.season,
		Episode:  work.episode,
		Position: work.position,
		Duration: work.duration,
		Ended:    true,
		At:       m.At,
	}
}

// unknownMark answers the first mark the message or one of its entries
// names that is neither watched nor cleared. Such a message is no mark,
// because a role cannot tell what its rows would hold.
func (m titleMark) unknownMark() (string, bool) {
	marks := []string{m.Mark}
	for _, episode := range m.Episodes {
		if episode.Mark != "" {
			marks = append(marks, episode.Mark)
		}
	}
	for _, mark := range marks {
		if mark != markWatched && mark != markCleared {
			return mark, true
		}
	}
	return "", false
}

// countWatched counts the rows of a mark that are watched.
func countWatched(works []markedWork) int {
	count := 0
	for _, work := range works {
		if work.mark == markWatched {
			count++
		}
	}
	return count
}
