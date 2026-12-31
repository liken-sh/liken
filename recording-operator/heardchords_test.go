package main

// Which notes of the keyboard count for the chords of a loop.

import (
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/studio-operator/studio"
)

func TestTheNotesThatCountForAChord(t *testing.T) {
	t.Parallel()
	began := time.Date(2026, 12, 30, 20, 0, 0, 0, time.UTC)
	note := func(key int, from, to time.Duration) heardNote {
		end := milliseconds(to)
		return heardNote{number: key, velocity: 80, start: milliseconds(from), end: &end}
	}
	for name, c := range map[string]struct {
		channel int
		// ago is how long the note is over.
		ago  time.Duration
		want int
	}{
		"a note":                       {1, time.Second, 1},
		"the drums":                    {drumsChannel, time.Second, 0},
		"half a bar of 32 beats at 40": {1, 24 * time.Second, 1},
		"long ago":                     {1, 31 * time.Second, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			book, now := newNotebook(began), began.Add(time.Minute)
			book.remember(pastNote{"keys", c.channel, note(60, 0, time.Minute-c.ago)}, now.Add(-c.ago))
			// The next note makes room.
			book.remember(pastNote{"keys", 1, note(76, time.Minute-time.Second, time.Minute)}, now)
			if got := len(book.keysPlayed(now)) - 1; got != c.want {
				t.Errorf("%d notes count, want %d", got, c.want)
			}
		})
	}
}

// Only the notes of a keyboard can be a chord of the loop. A Sequencer plays thousands of
// notes in an hour, and nobody asks for the ones that are over.
func TestOnlyTheNotesOfAKeyboardStayForTheChords(t *testing.T) {
	t.Parallel()
	began := time.Date(2026, 12, 30, 20, 0, 0, 0, time.UTC)
	now := began.Add(time.Second)
	feed := func() *noteFeed {
		book := newNotebook(began)
		note := heardNote{number: 40, velocity: 80, start: 500, end: new(600.)}
		book.hear(heardNotes{Now: 1000, Ports: []heardPortNotes{{Name: "bass", Connected: true, Channels: []heardChannel{{Channel: 2, Notes: []heardNote{note}}}}}}, now)
		book.view([]string{"bass"})
		return &noteFeed{book: book}
	}
	c := &control{notes: feed(), sequenced: feed()}
	c.sentLive(now)
	for name, each := range map[string]struct {
		feed *noteFeed
		want int
	}{"keyboard": {c.notes, 1}, "Sequencer": {c.sequenced, 0}} {
		if got := len(each.feed.book.keysPlayed(now)); got != each.want {
			t.Errorf("%d notes of the %s stay, want %d", got, name, each.want)
		}
	}
}

// fingers has the keys of some chords after each other, up to now. Each one has the seconds that
// it lasts, and the last one is still down.
func fingers(now time.Time, port string, seconds float64, chords ...[]int) (keys []playedKey) {
	each := time.Duration(seconds * float64(time.Second))
	for index, held := range chords {
		from := now.Add(-time.Duration(len(chords)-index) * each)
		for _, key := range held {
			keys = append(keys, playedKey{port: port, key: key, start: from, end: from.Add(each), down: index == len(chords)-1})
		}
	}
	return keys
}

func TestTheChordsOfTheKeysForTheLiveView(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC)
	c, f, g := []int{48, 60, 64, 67}, []int{53, 60, 65, 69}, []int{55, 59, 62, 67}
	for name, each := range map[string]struct {
		keys []playedKey
		want string
	}{
		"nobody plays":              {nil, " >"},
		"a chord":                   {fingers(now, "keys", 1, c), " >C"},
		"three chords":              {fingers(now, "keys", 1, c, f, g), "C F >G"},
		"one key":                   {fingers(now, "keys", 1, []int{60}), " >?"},
		"a melody":                  {fingers(now, "keys", .3, []int{60}, []int{62}, []int{64}), " >?"},
		"one key after a chord":     {fingers(now, "keys", 1, c, []int{60}), "C >?"},
		"the fingers come down":     {fingers(now, "keys", .05, c), " >?"},
		"a chord for a moment":      {fingers(now, "keys", .1, c, f, []int{60}), " >?"},
		"all fingers are up again":  {fingers(now, "keys", 1, c, nil), "C >"},
		"long ago":                  {fingers(now, "keys", 20, c, nil), " >"},
		"a chord that lasts longer": {fingers(now, "keys", 25, c), " >C"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			heard := chordsOfKeys("synth", each.keys, now)
			var past []string
			for _, chord := range heard.past {
				past = append(past, chord.name)
			}
			got := strings.Join(past, " ") + " >" + heard.now
			if heard.now == "" && !heard.from.IsZero() {
				got += "?"
			}
			if got != each.want || heard.input != "synth" {
				t.Errorf("the keys are %q of %s, want %q", got, heard.input, each.want)
			}
		})
	}
}

// An instrument has the chords of its notes while its keyboard is there, and those of its sound
// otherwise. The keys of another keyboard aren't its notes.
func TestTheNotesOfAnInstrumentNameItsChords(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		port      string
		connected bool
		want      string
	}{
		"its keyboard":     {"keys", true, "Am"},
		"no keyboard":      {"keys", false, "F"},
		"another keyboard": {"organ-keys", true, "F"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			now := time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC)
			book := newNotebook(now.Add(-time.Minute))
			var notes []heardNote
			for _, key := range []int{57, 60, 64} {
				notes = append(notes, heardNote{number: key, velocity: 80, start: 500})
			}
			book.hear(heardNotes{Now: 1000, Ports: []heardPortNotes{{Name: c.port, Connected: c.connected, Channels: []heardChannel{{Channel: 1, Notes: notes}}}}}, now.Add(-time.Second))
			from := practiceRoom(withSynth, func(s *studio.Studio) { s.Metadata.Generation = 1 })
			known := &control{notes: &noteFeed{book: book}}
			known.held.studios = []studio.Studio{from}
			known.seen.recorder = new(practice(findingChords("synth")))
			known.chords = &chordFeed{last: heardChords{{input: "synth", now: "F", from: now, soundedAt: now}}}
			if got := known.chordsNow(now).of("synth").now; got != c.want {
				t.Errorf("the chord is %q, want %q", got, c.want)
			}
		})
	}
}
