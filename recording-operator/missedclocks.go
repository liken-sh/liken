package main

// The clocks that the operator missed. A line of the recorder's GET /state says which
// frame of the files belongs to a moment now, and sessiontempo.go needs the line right
// after each break in the sound. The recorder keeps one line for each second, so an
// operator that was away gets them from GET /clocks (recorder/README.md), and places each
// break as if it had been there.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	// clocksTime is how long the recorder has for the whole answer. Its state waits
	// for that.
	clocksTime = 5 * time.Second

	// mostClocks is how many lines the operator keeps for one recorder. It is as many as
	// the recorder keeps, and one takes at most 40 bytes of the answer.
	mostClocks      = 4 * 3600
	mostClocksBytes = 40 * mostClocks

	// clockEvery is the longest time between two lines that came one after the other. The
	// recorder says one for each second of audio.
	clockEvery = 1500 * time.Millisecond

	// replayReach is how long after a change its first missed line can be. The drift of the
	// crystals adds a millisecond in 10 seconds, and an entry needs only 5 (movedBar). The
	// lines that come place a change with an older one.
	replayReach = 15 * time.Second
)

// missesClocks reports whether the recorder said lines between two that the operator
// heard. last is nil when it heard none before.
func missesClocks(last, next *filesClock) bool {
	return next != nil && (last == nil || time.Duration(next.Nanoseconds-last.Nanoseconds) > clockEvery)
}

// recall asks for the clocks that this reader missed before a line. Without an answer,
// the session has only what can be told from the lines that come. A recorder from before
// GET /clocks answers with 404.
func (r *stateReader) recall(ctx context.Context, next recorderState) {
	r.mu.Lock()
	last := r.newest.Clock
	r.mu.Unlock()
	if !r.tellsClocks || !missesClocks(last, next.Clock) {
		return
	}
	lines, err := r.askForClocks(ctx)
	if err != nil {
		return
	}
	lines = slices.DeleteFunc(lines, func(line [2]int64) bool { return line[0] >= next.Clock.Nanoseconds })
	missed := missedClocks(lines, last, next.SampleRate)
	if len(missed) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.missed = append(r.missed, missed...)
	r.missed = slices.Clone(r.missed[max(0, len(r.missed)-mostClocks):])
	r.newest.Clock = newestMissed(missed, last, next.Clock)
}

func (r *stateReader) askForClocks(ctx context.Context) ([][2]int64, error) {
	ctx, cancel := context.WithTimeout(ctx, clocksTime)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://%s/clocks", r.address), nil)
	if err != nil {
		return nil, err
	}
	response, err := r.transport.RoundTrip(request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the recorder answered GET /clocks with %s", response.Status)
	}
	var answer struct {
		// Clocks has the nanoseconds and the frame of each line.
		Clocks [][2]int64 `json:"clocks"`
	}
	err = json.NewDecoder(io.LimitReader(response.Body, mostClocksBytes)).Decode(&answer)
	return answer.Clocks, err
}

// missedClocks makes the clocks of the lines after the last one that the operator heard.
func missedClocks(lines [][2]int64, last *filesClock, rate int64) []filesClock {
	var missed []filesClock
	for _, line := range lines {
		if last != nil && line[0] <= last.Nanoseconds {
			continue
		}
		next := &filesClock{Nanoseconds: line[0], Frame: line[1]}
		next.follow(last, rate)
		missed, last = append(missed, *next), next
	}
	return missed
}

// newestMissed returns the clock from which the next line goes on. last is nil when this
// process heard no line before. It then came only now, so a break from before the first
// clock that the recorder still has counts as one that it finds at its return (moved).
func newestMissed(missed []filesClock, last, next *filesClock) *filesClock {
	newest := missed[len(missed)-1]
	if last == nil {
		newest.since = next.Nanoseconds
	}
	return &newest
}

// missed returns the clocks of a Recording's recorder that this process got later.
func (s *stateReaders) missed(recording string) []filesClock {
	held, found := s.running[recording]
	if !found {
		return nil
	}
	held.mu.Lock()
	defer held.mu.Unlock()
	return held.missed
}

// replay returns the entries of the status with those that an operator would have added
// that heard the missed lines when they came. It looks at each change with the first line
// after it, and with what the conductor had said by then. A change without a line soon after
// it is left to the lines that come. Another replay of the same lines
// adds nothing, because it goes on from the last entry.
func (j jam) replay(missed []filesClock, held []recording.TempoChange) []recording.TempoChange {
	for index, change := range j.said.Changes {
		at := sort.Search(len(missed), func(i int) bool { return missed[i].Nanoseconds > int64(change.Nanoseconds) })
		if at == len(missed) {
			break
		}
		if index+1 < len(j.said.Changes) && int64(j.said.Changes[index+1].Nanoseconds) < missed[at].Nanoseconds {
			continue
		}
		if time.Duration(missed[at].Nanoseconds-int64(change.Nanoseconds)) > replayReach {
			continue
		}
		then := j
		then.said.Bar, then.said.Changes, then.files = nil, j.said.Changes[:index+1], &missed[at]
		// The lines from now on can place more, so what these can't place decides nothing.
		if next := then.tempo(held); len(next) > 0 {
			held = next
		}
	}
	return held
}
