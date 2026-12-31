package main

// The connection of control to the chord finder. As with the tuner, the loop of control
// only ever takes what it said last.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/liken-sh/liken/midi-operator/chord"
)

const (
	// chordsSilence is how long the program can say nothing before control connects
	// again. It sends a line at least each second.
	chordsSilence = 3 * time.Second

	// heldIsHeard is how long the last chord in heard goes on after the held one began
	// when the two are the same. The beginning of a chord can move a little.
	heldIsHeard = 200 * time.Millisecond

	// longestMeter is more than any music has.
	longestMeter = 64

	// sourcePhone is the source of a song from the phone.
	sourcePhone = "phone"
)

// chordLine is one line of GET /state. The times are nanoseconds on the clock of the
// program's machine.
type chordLine struct {
	Time   int64  `json:"time"`
	Source string `json:"source"`
	Now    *struct {
		Name string `json:"name"`
		From int64  `json:"from"`
		Sure bool   `json:"sure"`
	} `json:"now"`
	Next *struct {
		Name string `json:"name"`
		At   int64  `json:"at"`
		Sure bool   `json:"sure"`
	} `json:"next"`
	Heard []struct {
		Name string `json:"name"`
		From int64  `json:"from"`
		To   int64  `json:"to"`
		Sure bool   `json:"sure"`
	} `json:"heard"`
	Beat int64 `json:"beat"`
	Form *struct {
		Beats  int   `json:"beats"`
		Meter  int   `json:"meter"`
		Began  int64 `json:"began"`
		Chords []struct {
			Name string `json:"name"`
			Beat int    `json:"beat"`
		} `json:"chords"`
	} `json:"form"`
}

func readChordLine(line []byte) (chordLine, error) {
	var state chordLine
	err := json.Unmarshal(line, &state)
	if err == nil && state.Time == 0 {
		err = fmt.Errorf("the line %q has no time", line)
	}
	return state, err
}

// songChords is what the program knows of a song, on the clock of control. A name is
// empty while something sounds that it isn't sure of.
type songChords struct {
	// source is empty until the first line.
	source string
	// from is when the chord of now began. It is zero while nothing sounds, and
	// soundedAt is when something last did.
	now       string
	from      time.Time
	soundedAt time.Time
	// next is empty when nobody is sure.
	next string
	at   time.Time
	// past has the sure chords before now, oldest first.
	past []pastChord
	form *songForm
}

type pastChord struct {
	name     string
	from, to time.Time
}

// songForm is what comes around again, such as 12 bars. Each half of a bar has a name, or
// none when the chord before goes on.
type songForm struct {
	halves []string
	began  time.Time
	bar    time.Duration
	// middle is the part of a bar before its second half.
	middle float64
}

// chordsAt is where the program is, and the address of the splitter that it needs to know
// when the player hears a song. The program can't read the Recorder itself.
type chordsAt struct{ address, splitter string }

func (a chordsAt) path() string {
	if a.splitter == "" {
		return "/state"
	}
	return "/state?splitter=" + url.QueryEscape(a.splitter)
}

// chordFeed follows the program at one address.
type chordFeed struct {
	at   chordsAt
	stop context.CancelFunc

	mu    sync.Mutex
	clock remoteClock
	last  songChords
	// held is the sure chord that sounded last, until the finder has it in heard.
	held pastChord
}

// startChords begins with what the connection before it said.
func startChords(ctx context.Context, running *sync.WaitGroup, transport http.RoundTripper, at chordsAt, last songChords, changed func()) *chordFeed {
	ctx, cancel := context.WithCancel(ctx)
	f := &chordFeed{at: at, stop: cancel, last: last}
	stream := lineStream{program: "chord finder", transport: transport, address: at.address, path: at.path(), silence: chordsSilence, ended: func() {
		// The chords stay for the short time that another connection takes. The line ends
		// by itself when nobody says any more that something sounds.
		f.mu.Lock()
		f.clock = remoteClock{}
		f.mu.Unlock()
		changed()
	}}
	running.Go(func() {
		keepFollowing(ctx, stream, paced(ctx, func(line []byte) error {
			state, err := readChordLine(line)
			if err != nil {
				return err
			}
			f.hear(state, time.Now())
			changed()
			return nil
		}))
	})
	return f
}

func (f *chordFeed) take() songChords {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.last
}

func (f *chordFeed) hear(line chordLine, arrival time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.clock.hear(time.Duration(line.Time), time.Duration(arrival.UnixNano()), arrival)
	local := func(remote int64) time.Time {
		return arrival.Add(f.clock.local(time.Duration(remote)) - time.Duration(arrival.UnixNano()))
	}
	next := songChords{source: line.Source, soundedAt: f.last.soundedAt}
	if now := line.Now; now != nil {
		next.now, next.from, next.soundedAt = sureName(now.Name, now.Sure), local(now.From), arrival
	}
	if after := line.Next; after != nil && sureName(after.Name, after.Sure) != "" {
		next.next, next.at = after.Name, local(after.At)
	}
	for _, each := range line.Heard {
		if name := sureName(each.Name, each.Sure); name != "" {
			next.past = append(next.past, pastChord{name, local(each.From), local(each.To)})
		}
	}
	next.form = line.readForm(local)
	f.hold(&next, arrival)
	f.last = next
}

// hold keeps the chord that the finder isn't sure of any more. The finder has it in heard
// only when it knows when the chord ended, some tenths of a second later.
func (f *chordFeed) hold(next *songChords, arrival time.Time) {
	switch {
	case next.now != "":
		f.held = pastChord{}
	case f.last.now != "":
		f.held = pastChord{f.last.now, f.last.from, arrival}
	}
	if f.held.name == "" {
		return
	}
	if last := len(next.past) - 1; last >= 0 && next.past[last].to.Sub(f.held.from) > heldIsHeard {
		f.held = pastChord{}
		return
	}
	next.past = append(next.past, f.held)
}

// sureName returns a name that the page can show, or an empty one.
func sureName(name string, sure bool) string {
	if _, err := chord.Read(name); err != nil || !sure {
		return ""
	}
	return name
}

// readForm returns nil without a form that fits on the line of a loop.
func (l chordLine) readForm(local func(int64) time.Time) *songForm {
	form := l.Form
	if form == nil || l.Beat <= 0 || form.Began == 0 || form.Meter < 2 || form.Meter > longestMeter ||
		form.Beats < form.Meter || form.Beats > longestLoop*form.Meter || form.Beats%form.Meter != 0 || len(form.Chords) == 0 {
		return nil
	}
	// The second chord of a bar begins in its middle, as in a loop.
	half := (form.Meter + 1) / 2
	halves := make([]string, 2*form.Beats/form.Meter)
	for _, each := range form.Chords {
		if each.Beat < 0 || each.Beat >= form.Beats || sureName(each.Name, true) == "" {
			return nil
		}
		at := 2 * (each.Beat / form.Meter)
		if each.Beat%form.Meter >= half {
			at++
		}
		halves[at] = each.Name
	}
	if !slices.ContainsFunc(halves, func(name string) bool { return name != "" }) {
		return nil
	}
	return &songForm{
		halves: halves, began: local(form.Began), bar: time.Duration(l.Beat * int64(form.Meter)),
		middle: float64(half) / float64(form.Meter),
	}
}

// lookChords starts and stops the connection.
func (c *control) lookChords(ctx context.Context) {
	var at chordsAt
	if c.seen.recorder != nil {
		at = chordsAt{c.seen.recorder.Status.ChordsAddress, c.seen.recorder.Status.SplitterAddress}
	}
	last := c.chordsOfSong()
	if c.chords != nil && c.chords.at != at {
		c.chords.stop()
		c.chords = nil
	}
	if c.chords == nil && at.address != "" {
		c.chords = startChords(ctx, &c.live, c.transport, at, last, c.tell)
	}
}

// chordsOfSong returns nothing without such a program.
func (c *control) chordsOfSong() songChords {
	if c.chords == nil {
		return songChords{}
	}
	return c.chords.take()
}
