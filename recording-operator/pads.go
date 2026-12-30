package main

// The pads of a MIDI keyboard that do what keys of the page do. The listener reads
// them with the notes, and a hit goes into the queue of the keys. So every rule for a
// key holds for a pad.
//
// A pad can start and end a session. So a hit counts once and at once, or never: a
// line of the listener can come late, twice, or after another connection.

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const (
	// freshHit is the age at which a hit does nothing any more.
	freshHit = time.Second

	// oneHit is how long after a hit another note belongs to it. A pad beside the
	// one that somebody hits can sound along, and an old pad can send its note
	// twice.
	oneHit = 50 * time.Millisecond

	// sameMoment is how long after the first note of a hit a harder one is the pad that
	// somebody meant. A keyboard sends the notes of one hit one after the other.
	sameMoment = 10 * time.Millisecond

	// settled is how long control waits for that note. The listener sends its line at
	// the first note, and the next one up to 20 ms later. The network can delay that one
	// too.
	settled = 40 * time.Millisecond

	// oneRoll is the longest time between two hits of a roll.
	oneRoll = twicePressed

	// clockDoubt is the largest error of the listener's clock with which control
	// still tells the age of a hit.
	clockDoubt = 250 * time.Millisecond

	// padsPatience is how long the pads can be away before the page says so. A new
	// connection takes a moment.
	padsPatience = 2 * time.Second
)

// portOfPads returns the port with the pads, or why there is none. A port that isn't
// there has no node.
func portOfPads(ports []heardPort, studioName, name string) (heardPort, *waiting) {
	named := slices.DeleteFunc(slices.Clone(ports), func(p heardPort) bool { return !slices.Contains(p.names, name) })
	switch {
	case len(named) == 0:
		return heardPort{}, &waiting{reasonPortNotFound, fmt.Sprintf("No instrument of the Studio %s has a playedFrom port with the name %q", studioName, name)}
	case len(named) > 1:
		return heardPort{}, &waiting{reasonPortAmbiguous, fmt.Sprintf("The Studio %s has %d different playedFrom ports with the name %q. Give the one with the pads a name of its own", studioName, len(named), name)}
	case named[0].node == "":
		return named[0], &waiting{reasonPortsMissing, fmt.Sprintf("No device is on the port %s now. Turn the keyboard on and check its cable", name)}
	}
	return named[0], nil
}

// padWiring says which notes are pads, and which key each of them is.
type padWiring struct {
	// port is the name that the listener has for it.
	port    string
	channel int
	// plays has the instruments that the port plays.
	plays []string
	codes map[int]uint16
}

// codeOfKey returns the code of a key by its name. The digits have one name
// together, so none of them has a code.
func codeOfKey(name string) (uint16, bool) {
	for code, known := range keyNames {
		if known == name && name != "digit" {
			return code, true
		}
	}
	return 0, false
}

// wirePads returns nil while no pad can do anything.
func wirePads(r *recording.Recorder, from *studio.Studio) *padWiring {
	if r == nil || r.Spec.ReadsPads() == nil || from == nil {
		return nil
	}
	current, err := from.CurrentInstruments()
	if err != nil {
		return nil
	}
	pads := *r.Spec.ReadsPads()
	port, why := portOfPads(heardPorts(current), from.Metadata.Name, pads.Port)
	if why != nil {
		return nil
	}
	wired := &padWiring{port: port.request, plays: port.plays, channel: pads.Channel, codes: map[int]uint16{}}
	for _, pad := range pads.Mapped() {
		if code, known := codeOfKey(pad.Key); known {
			wired.codes[pad.Note] = code
		}
	}
	return wired
}

// padReader finds the hits in the lines of the listener. Every time in it that is a
// time.Duration counts from began.
type padReader struct {
	// wired is nil without pads, and the reader then does nothing.
	wired *padWiring
	began time.Time

	// asked is when control sent the request of this connection, and fresh is true
	// until its first line.
	asked time.Time
	fresh bool
	clock remoteClock

	// newest is the start of the last note that was looked at, and hit the one of the
	// first note of the last hit, both on the listener's clock.
	newest, hit float64
	// open is a hit whose hardest note isn't known yet, and nil without one.
	open *openHit
	// last has when somebody last hit a pad for one of the onceKeys, and connected when
	// the first line of this connection came.
	last      map[uint16]time.Time
	connected time.Time
	// works means that a hit would count now, also one that could belong to a roll.
	works bool
}

// openHit is the hardest note of a hit so far. at is when somebody hit the pad, and
// arrived when the first line of the hit came.
type openHit struct {
	note        heardNote
	at, arrived time.Time
}

// onceKeys begin, end, or throw away something. Many keyboards repeat the note of a pad
// that somebody holds, and people drum on a pad. A computer keyboard marks its repeats, and
// these keys ignore them. Of a roll on a pad, they take only the first hit. The other
// keys have no such rule, because people hit b and the arrows fast on purpose.
var onceKeys = map[string]bool{"space": true, "backspace": true, "delete": true, "x": true, "j": true, "l": true}

// asks is for each new connection.
func (r *padReader) asks(at time.Time) { r.asked, r.fresh = at, true }

func (r *padReader) ends() { r.works = false }

// takesPresses reports whether the onceKeys work too. Right after a new connection, a hit
// could belong to a roll.
func (r *padReader) takesPresses(now time.Time) bool {
	return r.works && now.Sub(r.connected) > oneRoll
}

var (
	errClockUnknown = errors.New("the first line took too long to tell the time of the pads")
	errClockJumped  = errors.New("the clock of the listener is another one than before, so nobody knows how old its lines are")
)

// hear takes a line, and returns the keys that somebody hit. When a hit is still open
// after it, the caller calls settle. The notes of the pads leave the line, because they
// aren't music. After an error, another connection has to begin.
func (r *padReader) hear(line *heardNotes, arrival time.Time) ([]keyPress, error) {
	if r.wired == nil {
		return nil, nil
	}
	present := arrival.Sub(r.began)
	if err := r.setClock(fromMilliseconds(line.Now), present, arrival); err != nil {
		return nil, err
	}
	if r.fresh {
		// Everything in the first line is from before the connection.
		r.fresh, r.newest, r.hit, r.connected = false, line.Now, math.Inf(-1), arrival
	}
	notes, connected := r.take(line)
	r.works = connected && present-r.clock.local(fromMilliseconds(line.Now)) < freshHit
	slices.SortStableFunc(notes, func(a, b heardNote) int { return cmp.Compare(a.start, b.start) })
	var keys []keyPress
	for _, note := range notes {
		at := r.began.Add(min(r.clock.local(fromMilliseconds(note.start)), present))
		switch {
		case note.start > r.hit+milliseconds(oneHit):
			keys = append(keys, r.close(arrival)...)
			r.hit, r.open = note.start, &openHit{note, at, arrival}
		case r.open != nil && note.velocity > r.open.note.velocity && note.start <= r.hit+milliseconds(sameMoment):
			r.open.note, r.open.at = note, at
		}
	}
	return append(keys, r.settle(arrival)...), nil
}

// settle returns the key of the open hit, once no harder note can belong to it.
func (r *padReader) settle(now time.Time) []keyPress {
	if r.open == nil || now.Sub(r.open.arrived) < settled {
		return nil
	}
	return r.close(now)
}

func (r *padReader) close(now time.Time) []keyPress {
	if r.open == nil {
		return nil
	}
	note, at := r.open.note, r.open.at
	r.open = nil
	code, mapped := r.wired.codes[note.number]
	if !mapped || r.rolls(code, at) || now.Sub(at) >= freshHit {
		return nil
	}
	return []keyPress{{code: code, pad: true, at: at}}
}

// rolls reports whether a hit belongs to a roll that began before it. Each hit of the
// roll counts for that, also one that did nothing. Nobody knows the hits from before the
// connection, so a hit right after its first line can belong to a roll too. A press that
// is lost is better than one that nobody made, which could end a session.
func (r *padReader) rolls(code uint16, at time.Time) bool {
	if !onceKeys[keyNames[code]] {
		return false
	}
	before := r.last[code]
	if r.last == nil {
		r.last = map[uint16]time.Time{}
	}
	r.last[code] = at
	return at.Sub(before) <= oneRoll || at.Sub(r.connected) <= oneRoll
}

// setClock compares the clock of the listener with this one. A line that waited in the
// network looks new by its own time, and the difference of the clocks tells its age.
//
// That needs one line that didn't wait. The listener makes the first one after the
// request, so its delay is at most the time since then. When a later line shows that
// even that one waited longer, one of the two machines slept, and lines of before can
// still be on their way.
func (r *padReader) setClock(now, present time.Duration, arrival time.Time) error {
	if r.fresh {
		if arrival.Sub(r.asked) > clockDoubt {
			return errClockUnknown
		}
		r.clock = remoteClock{}
		r.clock.hear(now, present, arrival)
		return nil
	}
	before := r.clock.local(now)
	r.clock.hear(now, present, arrival)
	if before-r.clock.local(now) > clockDoubt {
		return errClockJumped
	}
	return nil
}

// take removes the mapped notes from a line. It returns every new note on the channel
// of the pads, also those of pads without a key, and whether the port has a device.
func (r *padReader) take(line *heardNotes) (hits []heardNote, connected bool) {
	newest := r.newest
	for _, port := range line.Ports {
		if port.Name != r.wired.port {
			continue
		}
		connected = port.Connected
		for index := range port.Channels {
			channel := &port.Channels[index]
			if channel.Channel != r.wired.channel {
				continue
			}
			var music []heardNote
			for _, note := range channel.Notes {
				// A line repeats what still sounds, and can come twice.
				if note.start > r.newest {
					hits, newest = append(hits, note), max(newest, note.start)
				}
				if _, mapped := r.wired.codes[note.number]; !mapped {
					music = append(music, note)
				}
			}
			channel.Notes = music
		}
	}
	r.newest = newest
	return hits, connected
}

// historyInstrument is an instrument in the recorder's GET /overview.
type historyInstrument struct {
	Name     string           `json:"name"`
	Channels []historyChannel `json:"channels"`
}

type historyChannel struct {
	Channel int             `json:"channel"`
	Seconds []historySecond `json:"seconds"`
}

// historySecond has a second and [key, milliseconds] for each key that was down.
type historySecond struct {
	second float64
	keys   [][2]float64
}

func (s *historySecond) UnmarshalJSON(body []byte) error {
	return json.Unmarshal(body, &[]any{&s.second, &s.keys})
}

func (s historySecond) MarshalJSON() ([]byte, error) { return json.Marshal([]any{s.second, s.keys}) }

// takePast removes the mapped notes from the history, as take does from a line. The
// history doesn't say which port a note came from. So another keyboard on the channel
// of the pads loses these notes too, until somebody plays them again.
func (w *padWiring) takePast(instruments []historyInstrument) {
	for index := range instruments {
		each := &instruments[index]
		if !slices.Contains(w.plays, each.Name) {
			continue
		}
		for at := range each.Channels {
			channel := &each.Channels[at]
			if channel.Channel != w.channel {
				continue
			}
			for number := range channel.Seconds {
				held := &channel.Seconds[number]
				held.keys = slices.DeleteFunc(held.keys, func(key [2]float64) bool { return w.codes[int(key[0])] != 0 })
			}
			channel.Seconds = slices.DeleteFunc(channel.Seconds, func(s historySecond) bool { return len(s.keys) == 0 })
		}
		each.Channels = slices.DeleteFunc(each.Channels, func(c historyChannel) bool { return len(c.Seconds) == 0 })
	}
}

// signs has the keys that the help prints as signs.
var signs = map[string]string{"↑": "up", "↓": "down", "←": "left", "→": "right", "−": "-"}

// padWords says which pads do what the keys of a line of the help do, such as pad 5, by
// the label that is printed on it. A pad without a label is note 40. Two keys with one
// pad each are pads 1, 2, and otherwise the text names the key, as in ← pad 1. A pad has no
// shift, so it never does what such a key does.
func padWords(r *recording.Recorder, shown string) string {
	if r == nil || r.Spec.ReadsPads() == nil {
		return ""
	}
	keys := strings.Fields(shown)
	if slices.Contains(keys, "shift") {
		return ""
	}
	var words []string
	pairs := make([][]string, 0, len(keys))
	for _, shown := range keys {
		key := cmp.Or(signs[shown], strings.ToLower(shown))
		var labels, notes []string
		for _, pad := range r.Spec.ReadsPads().Mapped() {
			switch {
			case pad.Key != key:
			case pad.Label != "":
				labels = append(labels, pad.Label)
			default:
				notes = append(notes, strconv.Itoa(pad.Note))
			}
		}
		var found []string
		if len(labels) > 0 {
			found = append(found, "pad "+strings.Join(labels, " or "))
		}
		if len(notes) > 0 {
			found = append(found, "note "+strings.Join(notes, " or "))
		}
		if len(found) == 0 {
			continue
		}
		if len(labels)+len(notes) == 1 {
			pairs = append(pairs, strings.SplitN(found[0], " ", 2))
		}
		text := strings.Join(found, " or ")
		if len(keys) > 1 {
			text = shown + " " + text
		}
		words = append(words, text)
	}
	if len(keys) == 2 && len(pairs) == 2 && pairs[0][0] == pairs[1][0] {
		return pairs[0][0] + "s " + pairs[0][1] + ", " + pairs[1][1]
	}
	return strings.Join(words, ", ")
}

// padsLost reports whether somebody could hit a pad and nothing would happen. Once the
// page said so, it says it until every pad works again, because people wait for that and
// then hit one.
func (c *control) padsLost(now time.Time) bool {
	if c.seen.recorder == nil || c.seen.recorder.Spec.ReadsPads() == nil {
		c.padsWorked, c.padsMissed = time.Time{}, false
		return false
	}
	works, takesPresses := false, false
	if c.notes != nil {
		works, takesPresses = c.notes.padsWork(now)
	}
	if c.padsWorked.IsZero() || works {
		c.padsWorked = now
	}
	c.padsMissed = now.Sub(c.padsWorked) >= padsPatience || c.padsMissed && !takesPresses
	return c.padsMissed
}
