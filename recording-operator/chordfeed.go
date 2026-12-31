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
)

// chordLine is one line of GET /state of the chord finder, whose contract is recorder/CHORDS.md. A
// line comes at each change, and at least once a second. The inputs are always all there, in the
// order of spec.chords.inputs. The times are nanoseconds on the clock of the program's machine, and
// the moments at which somebody hears the sound. time is when the line was sent, so that control
// can translate the others.
type chordLine struct {
	Time   int64            `json:"time"`
	Inputs []chordLineInput `json:"inputs"`
}

type chordLineInput struct {
	Name string `json:"name"`
	Now  *struct {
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

// heardChords has the chords of the inputs, in the order of spec.chords.inputs.
type heardChords []songChords

func (h heardChords) of(input string) songChords {
	at := slices.IndexFunc(h, func(s songChords) bool { return s.input == input })
	if at < 0 {
		return songChords{input: input}
	}
	return h[at]
}

// songChords is what somebody hears on one input, on the clock of control. A name is
// empty while something sounds that nobody is sure of.
type songChords struct {
	input string
	// heardAt is when the finder last said something about the input. keys has the notes that
	// play an instrument, and is nil without a keyboard. Without both, nobody hears the input.
	heardAt time.Time
	keys    func() []playedKey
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
	// held is the sure chord that sounded last, until the finder has it in heard.
	held pastChord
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
	last  heardChords
}

// startChords begins with what the connection before it said.
func startChords(ctx context.Context, running *sync.WaitGroup, transport http.RoundTripper, at chordsAt, last heardChords, changed func()) *chordFeed {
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

func (f *chordFeed) take() heardChords {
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
	// A new list, because the pages have the one of before.
	var next heardChords
	for _, input := range line.Inputs {
		next = append(next, input.read(f.last.of(input.Name), local, arrival))
	}
	f.last = next
}

// read returns what a line says about one input. before is what the line before it said.
func (line chordLineInput) read(before songChords, local func(int64) time.Time, arrival time.Time) songChords {
	next := songChords{input: line.Name, heardAt: arrival, soundedAt: before.soundedAt}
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
	next.hold(before, arrival)
	return next
}

// hold keeps the chord that the finder isn't sure of any more. The finder has it in heard
// only when it knows when the chord ended, some tenths of a second later.
func (s *songChords) hold(before songChords, arrival time.Time) {
	switch {
	case s.now != "":
		return
	case before.now != "":
		s.held = pastChord{before.now, before.from, arrival}
	default:
		s.held = before.held
	}
	if s.held.name == "" {
		return
	}
	if last := len(s.past) - 1; last >= 0 && s.past[last].to.Sub(s.held.from) > heldIsHeard {
		s.held = pastChord{}
		return
	}
	s.past = append(s.past, s.held)
}

// sureName returns a name that the page can show, or an empty one.
func sureName(name string, sure bool) string {
	if _, err := chord.Read(name); err != nil || !sure {
		return ""
	}
	return name
}

// readForm returns nil without a form that fits on the line of a loop.
func (l chordLineInput) readForm(local func(int64) time.Time) *songForm {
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
	last := c.chordsHeard()
	if c.chords != nil && c.chords.at != at {
		c.chords.stop()
		c.chords = nil
	}
	if c.chords == nil && at.address != "" {
		c.chords = startChords(ctx, &c.live, c.transport, at, last, c.tell)
	}
}

// chordsHeard is what the program said last, and nothing without one.
func (c *control) chordsHeard() heardChords {
	if c.chords == nil {
		return nil
	}
	return c.chords.take()
}

// chordsNow has every input that the Recorder names, in its order. The notes of an instrument
// name its chords better than its sound does.
func (c *control) chordsNow(now time.Time) heardChords {
	if c.seen.recorder == nil {
		return nil
	}
	from, heard, chords := c.wired(), c.chordsHeard(), heardChords(nil)
	for _, input := range c.seen.recorder.Spec.ChordInputs() {
		next := heard.of(input)
		if from != nil {
			if keys, there := c.notesOf(from, input, now); there {
				next = chordsOfKeys(input, keys, now)
			}
		}
		chords = append(chords, next)
	}
	return chords
}
