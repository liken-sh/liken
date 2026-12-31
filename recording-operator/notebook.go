package main

// The notes that the listener reports, for the lines of the screen.
//
// The screen has to get every note, also one that began and ended between
// two lines. So a note that ended stays here until a line had it.

import (
	"cmp"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"
)

// heardNote is one note of a line of GET /notes: its number, its velocity,
// its start, and its end, or null while the key is down.
type heardNote struct {
	number, velocity int
	start            float64
	end              *float64
}

func (n *heardNote) UnmarshalJSON(body []byte) error {
	var fields []*float64
	if err := json.Unmarshal(body, &fields); err != nil {
		return err
	}
	if len(fields) != 4 || fields[0] == nil || fields[1] == nil || fields[2] == nil {
		return errors.New("a note must have a number, a velocity, a start, and an end")
	}
	n.number, n.velocity, n.start, n.end = int(*fields[0]), int(*fields[1]), *fields[2], fields[3]
	return nil
}

func (n heardNote) MarshalJSON() ([]byte, error) {
	return json.Marshal([]any{n.number, n.velocity, n.start, n.end})
}

// heardNotes is one line of GET /notes. The times are milliseconds on the
// listener's clock.
type heardNotes struct {
	Now   float64          `json:"now"`
	Ports []heardPortNotes `json:"ports"`
}

type heardPortNotes struct {
	Name      string         `json:"name"`
	Connected bool           `json:"connected"`
	Channels  []heardChannel `json:"channels"`
}

type heardChannel struct {
	Channel     int            `json:"channel"`
	Notes       []heardNote    `json:"notes"`
	Controllers map[string]int `json:"controllers"`
	Bend        float64        `json:"bend"`
}

// noteKey is a note as the listener knows it.
type noteKey struct {
	port            string
	channel, number int
	start           float64
}

// notebook has the notes of one connection to the listener. The times in
// it are milliseconds since began.
type notebook struct {
	began time.Time
	clock remoteClock

	ports []heardPortNotes
	notes map[noteKey]*notedNote
	// past has the notes of the last seconds that no line needs any more, for the chords
	// (heardchords.go).
	past []pastNote
	// ended has the notes that the last line said were over. The listener
	// can repeat a line, and those notes aren't new.
	ended map[noteKey]bool

	// playedAt is when a key last went down or up.
	playedAt time.Time
	// touched has when that was on each port that has a device now. Nobody knows what
	// was before the port or the connection came, so it begins with that time.
	touched map[string]time.Time
}

type notedNote struct {
	heardNote
	// shown means that a drawn line has the end of the note.
	shown bool
}

func newNotebook(began time.Time) *notebook {
	return &notebook{began: began, notes: map[noteKey]*notedNote{}, touched: map[string]time.Time{}}
}

func milliseconds(d time.Duration) float64 { return float64(d/(100*time.Microsecond)) / 10 }

func fromMilliseconds(value float64) time.Duration {
	return time.Duration(value * float64(time.Millisecond))
}

// playedLately is the age at which a key says nothing about now. After a
// new connection, the listener can send notes from before it.
const playedLately = 2 * time.Second

// hear takes one line.
func (b *notebook) hear(line heardNotes, arrival time.Time) {
	b.clock.hear(fromMilliseconds(line.Now), arrival.Sub(b.began), arrival)
	present := milliseconds(arrival.Sub(b.began))
	// A time of the listener's future would be a note that isn't there yet.
	local := func(remote float64) float64 {
		return min(milliseconds(b.clock.local(fromMilliseconds(remote))), present)
	}
	played := func(port string, remote float64) {
		b.touched[port] = arrival
		if fromMilliseconds(line.Now-remote) < playedLately {
			b.playedAt = arrival
		}
	}

	before := b.ended
	b.ports, b.ended = line.Ports, map[noteKey]bool{}
	sounding := map[noteKey]bool{}
	for _, port := range line.Ports {
		if _, known := b.touched[port.Name]; !known {
			b.touched[port.Name] = arrival
		}
		for _, channel := range port.Channels {
			for _, note := range channel.Notes {
				key := noteKey{port.Name, channel.Channel, note.number, note.start}
				if note.end != nil {
					b.ended[key] = true
				}
				held, known := b.notes[key]
				if !known {
					if before[key] {
						continue
					}
					held = &notedNote{heardNote: heardNote{number: note.number, velocity: note.velocity, start: local(note.start)}}
					b.notes[key] = held
					played(port.Name, note.start)
				}
				if note.end == nil {
					sounding[key] = true
				} else if held.end == nil {
					held.end = new(max(local(*note.end), held.start))
					played(port.Name, *note.end)
				}
			}
		}
	}
	maps.DeleteFunc(b.touched, func(name string, _ time.Time) bool {
		return !slices.ContainsFunc(line.Ports, func(p heardPortNotes) bool { return p.Name == name && p.Connected })
	})
	// A line has every key that is down, so the end of the others got lost.
	for key, held := range b.notes {
		if held.end == nil && !sounding[key] {
			held.end = new(present)
		}
	}
}

// close ends every note, because nobody knows about them any more.
func (b *notebook) close(at time.Time) {
	for _, held := range b.notes {
		if held.end == nil {
			held.end = new(milliseconds(at.Sub(b.began)))
		}
	}
	b.ports, b.ended, b.clock = nil, nil, remoteClock{}
	clear(b.touched)
}

// view returns what a line has now of some ports, with one entry for each
// channel that has something to show.
func (b *notebook) view(ports []string) []heardChannel {
	channels := map[int]*heardChannel{}
	of := func(number int) *heardChannel {
		if channels[number] == nil {
			channels[number] = &heardChannel{Channel: number, Notes: []heardNote{}, Controllers: map[string]int{}}
		}
		return channels[number]
	}
	for _, port := range b.ports {
		if !slices.Contains(ports, port.Name) {
			continue
		}
		for _, each := range port.Channels {
			if len(each.Controllers) == 0 && each.Bend == 0 {
				continue
			}
			held := of(each.Channel)
			for controller, value := range each.Controllers {
				held.Controllers[controller] = value
			}
			if each.Bend != 0 {
				held.Bend = each.Bend
			}
		}
	}
	for key, note := range b.notes {
		if slices.Contains(ports, key.port) {
			held := of(key.channel)
			held.Notes = append(held.Notes, note.heardNote)
			note.shown = note.end != nil
		}
	}
	list := []heardChannel{}
	for _, each := range channels {
		slices.SortFunc(each.Notes, func(x, y heardNote) int {
			return cmp.Or(cmp.Compare(x.start, y.start), cmp.Compare(x.number, y.number))
		})
		list = append(list, *each)
	}
	slices.SortFunc(list, func(x, y heardChannel) int { return cmp.Compare(x.Channel, y.Channel) })
	return list
}

// sent forgets the notes whose end is in the line that was drawn last. It
// also forgets the ones that ended long ago and that no instrument shows. It returns
// all of them.
func (b *notebook) sent(now time.Time) (over []pastNote) {
	old := milliseconds(now.Add(-playedLately).Sub(b.began))
	for key, held := range b.notes {
		if held.shown || held.end != nil && *held.end < old {
			over = append(over, pastNote{key.port, key.channel, held.heardNote})
			delete(b.notes, key)
		}
	}
	return over
}

// isUntouched reports whether it's known that nobody plays on some ports: each one has
// a device, no key and no pedal is down there, and none moved for a while.
func (b *notebook) isUntouched(ports []string, now time.Time) bool {
	for _, name := range ports {
		at, known := b.touched[name]
		if !known || now.Sub(at) < keyRings || b.holds(name) {
			return false
		}
	}
	return len(ports) > 0
}

// holds reports whether a key or the sustain pedal is down.
func (b *notebook) holds(port string) bool {
	for key, note := range b.notes {
		if key.port == port && note.end == nil {
			return true
		}
	}
	return slices.ContainsFunc(b.ports, func(p heardPortNotes) bool {
		return p.Name == port && slices.ContainsFunc(p.Channels, func(c heardChannel) bool { return c.Controllers["64"] >= 64 })
	})
}

// connected reports whether one of the ports has a device, and whether that
// is known.
func (b *notebook) connected(ports []string) (yes, known bool) {
	for _, port := range b.ports {
		if slices.Contains(ports, port.Name) {
			yes, known = yes || port.Connected, true
		}
	}
	return yes, known
}
