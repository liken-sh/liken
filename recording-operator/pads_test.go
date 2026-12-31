package main

// Which notes of the listener are hits of a pad. The rooms of padsroom_test.go have
// the whole way, from the listener to a Recording.

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// usual is the wiring of a keyboard whose pads have the usual keys.
func usual() *padWiring {
	wired := &padWiring{port: "keys", channel: 10, codes: map[int]uint16{}}
	for _, pad := range (recording.Pads{}).Mapped() {
		wired.codes[pad.Note], _ = codeOfKey(pad.Key)
	}
	return wired
}

// arrivedLine is a line of the listener, whose clock is 5 seconds ahead. Both times
// are milliseconds after the request.
type arrivedLine struct {
	made, arrives int
	channel       int
	notes         []heardNote
}

const listenerAhead = 5000

// struck is a note that began at a time after the request, and still sounds.
func struck(number, velocity, at int) heardNote {
	return heardNote{number: number, velocity: velocity, start: float64(at + listenerAhead)}
}

func letGo(n heardNote, at int) heardNote {
	n.end = new(float64(at + listenerAhead))
	return n
}

// drums is a line on the channel of the pads that arrives after 5 ms.
func drums(made int, notes ...heardNote) arrivedLine {
	return arrivedLine{made: made, arrives: made + 5, channel: 10, notes: notes}
}

func (l arrivedLine) heard() heardNotes {
	return heardNotes{Now: float64(l.made + listenerAhead), Ports: []heardPortNotes{
		{Name: "other", Connected: true, Channels: []heardChannel{{Channel: 10, Notes: []heardNote{struck(41, 127, l.made)}}}},
		{Name: "keys", Connected: true, Channels: []heardChannel{{Channel: l.channel, Notes: l.notes}}},
	}}
}

// read reads the lines of one connection. It returns the keys, each with its time
// after the request, and what of the last line is music.
func read(lines ...arrivedLine) (keys []string, music []heardNote, err error) {
	began := time.Now()
	last := began
	add := func(hits []keyPress) {
		for _, hit := range hits {
			keys = append(keys, fmt.Sprintf("%s at %d", keyNames[hit.code], hit.at.Sub(began).Milliseconds()))
		}
	}
	r := padReader{wired: usual(), began: began.Add(-time.Hour)}
	r.asks(began)
	for _, each := range lines {
		line := each.heard()
		next := began.Add(time.Duration(each.arrives) * time.Millisecond)
		// The timer of the feed.
		if r.open != nil && r.open.arrived.Add(settled).Before(next) {
			add(r.settle(r.open.arrived.Add(settled)))
		}
		last = next
		hits, failed := r.hear(&line, next)
		if failed != nil {
			return keys, nil, failed
		}
		add(hits)
		music = line.Ports[1].Channels[0].Notes
	}
	add(r.settle(last.Add(settled)))
	return keys, music, nil
}

func TestWhichNotesAreHits(t *testing.T) {
	t.Parallel()
	first := drums(0)
	space := struck(40, 90, 1000)
	cases := []struct {
		name  string
		lines []arrivedLine
		want  string
	}{
		{"a pad", []arrivedLine{first, drums(1010, space)}, "space at 1005"},
		{"a pad that is over in its first line", []arrivedLine{first, drums(1010, letGo(space, 1008))}, "space at 1005"},
		{"somebody holds the pad", []arrivedLine{first, drums(1010, space), drums(2010, space), drums(3010, space), drums(3500, letGo(space, 3490))}, "space at 1005"},
		{"the same line twice", []arrivedLine{first, drums(1010, letGo(space, 1008)), drums(1010, letGo(space, 1008))}, "space at 1005"},
		{"two hits", []arrivedLine{first, drums(1010, space), drums(1810, letGo(space, 1100), struck(40, 90, 1800))}, "space at 1005, space at 1805"},
		{"a harder pad much later in the hit", []arrivedLine{first, drums(1000, struck(41, 20, 1000)), drums(1020, struck(41, 20, 1000), struck(40, 110, 1015))}, "enter at 1005"},
		{"a harder pad whose line waited a little", []arrivedLine{first, drums(1000, struck(41, 20, 1000)), {made: 1003, arrives: 1035, channel: 10, notes: []heardNote{struck(41, 20, 1000), struck(40, 110, 1002)}}}, "space at 1007"},
		{"a roll on the space bar", []arrivedLine{first, drums(1010, space), drums(1210, struck(40, 90, 1200)), drums(1810, struck(40, 90, 1800)), drums(2410, struck(40, 90, 2400))}, "space at 1005"},
		{"two hits of another pad", []arrivedLine{first, drums(1010, struck(36, 90, 1000)), drums(1210, struck(36, 90, 1200))}, "left at 1005, left at 1205"},
		{"the neighbor is first, in a line of its own", []arrivedLine{first, drums(1000, struck(41, 20, 1000)), drums(1020, struck(41, 20, 1000), struck(40, 110, 1002))}, "space at 1007"},
		{"a pad that somebody held before the connection", []arrivedLine{drums(10, struck(40, 90, -500)), drums(1010, struck(40, 90, -500))}, ""},
		{"a pad of before the connection that comes later", []arrivedLine{drums(10), drums(30, struck(40, 90, 9))}, ""},
		{"another channel", []arrivedLine{first, {made: 1010, arrives: 1015, channel: 1, notes: []heardNote{space}}}, ""},
		{"a pad without a key", []arrivedLine{first, drums(1010, struck(60, 90, 1000))}, ""},
		{"a line that waited for a second", []arrivedLine{first, {made: 1010, arrives: 2010, channel: 10, notes: []heardNote{space}}}, ""},
		{"a line that waited a little", []arrivedLine{first, {made: 1010, arrives: 1900, channel: 10, notes: []heardNote{space}}}, "space at 1005"},
		{"lines that waited and come together", []arrivedLine{
			first, {made: 1010, arrives: 3300, channel: 10, notes: []heardNote{space}}, {made: 2010, arrives: 3300, channel: 10, notes: []heardNote{space}},
			{made: 3290, arrives: 3300, channel: 10, notes: []heardNote{letGo(space, 1500), struck(36, 90, 3280)}},
		}, "left at 3285"},
		{"the neighbor sounds along", []arrivedLine{first, drums(1010, struck(41, 20, 1000), struck(40, 90, 1004), struck(36, 15, 1005))}, "space at 1009"},
		{"the neighbor comes in the next line", []arrivedLine{first, drums(1010, space), drums(1030, space, struck(41, 100, 1020))}, "space at 1005"},
		{"a pad that sends its note twice", []arrivedLine{first, drums(1010, space), drums(1050, letGo(space, 1020), struck(40, 60, 1050))}, "space at 1005"},
		{"a pad without a key, hit harder than the one beside it", []arrivedLine{first, drums(1010, struck(40, 20, 1000), struck(60, 90, 1001))}, ""},
		{"two pads one after the other in one line", []arrivedLine{first, drums(1100, struck(36, 90, 1090), letGo(struck(37, 90, 1000), 1080))}, "right at 1005, left at 1095"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			keys, _, err := read(c.lines...)
			if got := strings.Join(keys, ", "); got != c.want || err != nil {
				t.Errorf("the keys are %q, %v, want %q", got, err, c.want)
			}
		})
	}
}

// Somebody drums on a pad, or holds one whose keyboard repeats its note, while the page
// connects to the listener again. The first note after that is no new press.
func TestARollThatGoesOnThroughANewConnectionIsOneHit(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		// strikes are milliseconds after the first request. The second one is at 1500.
		pad     int
		strikes []int
		want    string
	}{
		{"a roll on the space bar", 40, []int{800, 1100, 1400, 1700, 2000, 2300}, "space at 805"},
		{"a roll that began while the connection was away", 40, []int{1490, 1790, 2090, 2390}, ""},
		{"a hit after a rest", 40, []int{800, 1100, 1400, 2300}, "space at 805, space at 2305"},
		{"the arrows count each time", 36, []int{800, 1700}, "left at 805, left at 1705"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			began := time.Now()
			r := padReader{wired: usual(), began: began.Add(-time.Hour)}
			var keys []string
			hear := func(line heardNotes, at time.Time) {
				hits, err := r.hear(&line, at)
				if err != nil {
					t.Fatal(err)
				}
				for _, hit := range append(hits, r.settle(at.Add(settled))...) {
					keys = append(keys, fmt.Sprintf("%s at %d", keyNames[hit.code], hit.at.Sub(began).Milliseconds()))
				}
			}
			for made := 0; made < 2500; made += 10 {
				if made > 1200 && made < 1500 {
					// The connection is away.
					continue
				}
				if made == 0 || made == 1500 {
					r.asks(began.Add(time.Duration(made) * time.Millisecond))
				}
				var notes []heardNote
				for _, at := range c.strikes {
					if at <= made && at > made-10 {
						notes = append(notes, letGo(struck(c.pad, 90, at), at))
					}
				}
				line := drums(made, notes...)
				hear(line.heard(), began.Add(time.Duration(line.arrives)*time.Millisecond))
			}
			if got := strings.Join(keys, ", "); got != c.want {
				t.Errorf("the keys are %q, want %q", got, c.want)
			}
		})
	}
}

// Without a line that came at once, nobody knows how old the others are. A new
// connection brings one.
func TestAConnectionEndsWhenNobodyKnowsTheAgeOfAHit(t *testing.T) {
	t.Parallel()
	late := arrivedLine{made: 1010, arrives: 2500, channel: 10, notes: []heardNote{struck(40, 90, 1000)}}
	cases := []struct {
		name  string
		lines []arrivedLine
		want  error
	}{
		{"the first line waited", []arrivedLine{{made: 10, arrives: 2500, channel: 10}, late}, errClockUnknown},
		{"this machine slept", []arrivedLine{drums(0), {made: 1010, arrives: 400, channel: 10, notes: []heardNote{struck(40, 90, 1000)}}}, errClockJumped},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if keys, _, err := read(c.lines...); !errors.Is(err, c.want) || len(keys) != 0 {
				t.Errorf("the keys are %q and the error is %v, want none and %v", keys, err, c.want)
			}
		})
	}
}

// Many keyboards repeat the note of a pad that somebody holds.
func TestWhichPadsCanRoll(t *testing.T) {
	t.Parallel()
	const times = 8
	for _, each := range []struct {
		key  string
		want int
	}{
		{"space", 1}, {"backspace", 1}, {"delete", 1}, {"x", 1}, {"j", 1},
		{"b", times}, {"left", times}, {"down", times}, {"=", times}, {"]", times}, {"m", times}, {"enter", times},
	} {
		t.Run(each.key, func(t *testing.T) {
			code, _ := codeOfKey(each.key)
			began := time.Now()
			r := padReader{wired: &padWiring{port: "keys", channel: 10, codes: map[int]uint16{50: code}}, began: began}
			r.asks(began)
			got := 0
			for at := range times + 1 {
				made := 0
				line := drums(made).heard()
				if at > 0 {
					made = 1000 + at*125
					line = drums(made, struck(50, 90, made)).heard()
				}
				arrival := began.Add(time.Duration(made+5) * time.Millisecond)
				_, err := r.hear(&line, arrival)
				if err != nil {
					t.Fatal(err)
				}
				got += len(r.settle(arrival.Add(settled)))
			}
			if got != each.want {
				t.Errorf("of %d hits, %d count, want %d", times, got, each.want)
			}
		})
	}
}

// The times of the taps are those of the hits, however long each line takes.
func TestATempoFromPadsIsExact(t *testing.T) {
	t.Parallel()
	lines := []arrivedLine{drums(0)}
	for beat, late := range []int{5, 19, 60, 2, 33} {
		at := 1000 + beat*500
		lines = append(lines, arrivedLine{made: at, arrives: at + 5 + late, channel: 10, notes: []heardNote{struck(38, 90, at)}})
	}
	keys, _, err := read(lines...)
	if got := strings.Join(keys, ", "); got != "b at 1005, b at 1505, b at 2005, b at 2505, b at 3005" || err != nil {
		t.Errorf("the taps are %s, %v", got, err)
	}
}

func TestAPadIsNoMusic(t *testing.T) {
	t.Parallel()
	_, music, err := read(drums(0), drums(1010, struck(40, 90, 1000), struck(60, 80, 1002), letGo(struck(36, 90, 900), 950)))
	if err != nil || !slices.Equal(music, []heardNote{struck(60, 80, 1002)}) {
		t.Errorf("the music is %+v, %v, want only the note of the pad without a key", music, err)
	}
}

// A pad takes longer than a key until control knows of it.
func TestAPadIsForThePageThatWasOpenWhenSomebodyHitIt(t *testing.T) {
	t.Parallel()
	q := newKeyQueue()
	q.want(pageSongs, []uint16{enterKey})
	hit := func(code uint16, ago time.Duration) keyPress {
		return keyPress{code: code, pad: true, at: time.Now().Add(-ago)}
	}
	for _, each := range []keyPress{hit(spaceBar, time.Second), hit(enterKey, time.Second), hit(spaceBar, -time.Second), {code: enterKey}} {
		q.add(each)
	}
	var got []string
	for _, each := range all(q) {
		got = append(got, each.page)
	}
	if want := []string{pageMain, pageMain, pageSongs, pageSongs}; !slices.Equal(got, want) {
		t.Errorf("the hits are for the pages %q, want %q", got, want)
	}
}

func TestTheSpaceBarOfAPadAlwaysHasRoom(t *testing.T) {
	t.Parallel()
	q := newKeyQueue()
	q.want(pageMain, []uint16{enterKey})
	for range 3 * keyRoom {
		q.add(keyPress{code: enterKey, pad: true, at: time.Now()})
	}
	q.add(keyPress{code: spaceBar, pad: true, at: time.Now()})
	if got := all(q); len(got) != keyRoom+1 || got[keyRoom].code != spaceBar {
		t.Errorf("%d hits wait, want %d and the space bar", len(got), keyRoom)
	}
}

// hit hits the pad of a key, at this moment.
func (e *evening) hit(names ...string) {
	for _, name := range names {
		k := keyNamed(name)
		k.page, k.pad, k.at = e.p.id(), true, e.f.now
		e.carry(e.p.press(e.f, k))
	}
}

func TestAPadDoesWhatItsKeyDoes(t *testing.T) {
	t.Parallel()
	pages := allPages()
	for name, page := range listeningPages() {
		pages[name] = page
	}
	for name, page := range partsPage() {
		pages[name] = page
	}
	for name, page := range pages {
		if strings.Contains(name, "-name") || name == "main-clock-loop-typing" || name == "main-clock-loop-wrong" {
			// Somebody types there.
			continue
		}
		t.Run(name, func(t *testing.T) {
			for _, key := range keyNames {
				if key == "digit" {
					continue
				}
				e := page(t)
				if (key == "left" || key == "right") && e.p.padOpensNoBar(e.f) {
					// TestAPadOpensABarOnlyWhileTheClockStands has it.
					continue
				}
				if got, want := changedBy(e, func() { e.hit(key) }), asked(page(t), key); got != want {
					t.Errorf("the pad for %s asks for %q, and the key for %q", key, got, want)
				}
			}
		})
	}
}

func TestAPadWhileSomebodyTypesAName(t *testing.T) {
	t.Parallel()
	for name, page := range allPages() {
		if !strings.Contains(name, "-name") {
			continue
		}
		t.Run(name, func(t *testing.T) {
			for _, key := range keyNames {
				if key == "digit" || key == "space" {
					continue
				}
				e := page(t)
				if got := changedBy(e, func() { e.hit(key) }); got != "nothing" {
					t.Errorf("the pad for %s asks for %q in a field, want nothing", key, got)
				}
			}
			closed := page(t)
			closed.key("esc")
			e := page(t)
			e.hit("space")
			if e.p.field != nil {
				t.Error("the field is still open")
			}
			if closed.key("space"); e.seen() != closed.seen() || !e.runs() {
				t.Errorf("after the pad, the page is\n%s\nand after esc and space\n%s", e.seen(), closed.seen())
			}
		})
	}
}

// Whoever types doesn't know yet that the field is closed. In a take, an m would mute a
// layer, and after it, an x would throw the take away.
func TestTheNextLetterOfANameDoesNothingAfterAPad(t *testing.T) {
	t.Parallel()
	e := namingGuitar2(t)
	e.types("rhythm")
	e.hit("space")
	if got := changedBy(e, func() { e.types("mxsc") }); got != "nothing" {
		t.Errorf("the next letters ask for %q, want nothing", got)
	}
	e.wait(time.Second)
	if e.hit("space"); e.runs() {
		t.Error("the take goes on after a second hit")
	}
	for _, layer := range e.song().Spec.Layers {
		if strings.Contains(layer.Name, "rhythm") {
			t.Errorf("a layer has the name %q, which nobody saved", layer.Name)
		}
	}
}

// Everything that begins a take has to end with the space bar, also right after a pad.
func TestTheSpaceBarWorksAfterAPadClosedAField(t *testing.T) {
	t.Parallel()
	e := namingGuitar2(t)
	e.types("rhythm")
	e.hit("space")
	e.wait(time.Second)
	if e.key("space"); e.p.busy() {
		t.Error("the space bar didn't end the take one second after the pad")
	}
}

// The hit waited in the network, and somebody used the keyboard meanwhile.
func TestAHitThatAKeyOvertookDoesNothing(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ pad, key, want string }{
		{"space", "space", "nothing"}, {"enter", "space", "nothing"}, {"backspace", "up", "nothing"},
		{"space", "enter", "complaint=" + spaceTooLate},
	} {
		t.Run(c.pad+" after "+c.key, func(t *testing.T) {
			e := opened(t, withChorus("guitar", "guitar 2")).saving()
			k := keyNamed(c.pad)
			k.pad, k.at = true, e.f.now
			e.wait(100 * time.Millisecond)
			e.key(c.key)
			e.wait(800 * time.Millisecond)
			k.page = e.p.id()
			if got := changedBy(e, func() { e.carry(e.p.press(e.f, k)) }); got != c.want {
				t.Errorf("the hit asks for %q, want %q", got, c.want)
			}
		})
	}
}

// late has somebody hit the pad for space, and then do something else before control
// knows of the hit.
func (e *evening) late(others func()) {
	k := keyNamed("space")
	// The queue notes the page of the moment of the hit.
	k.page, k.pad, k.at = e.p.id(), true, e.f.now
	e.wait(100 * time.Millisecond)
	others()
	e.wait(100 * time.Millisecond)
	e.carry(e.p.press(e.f, k))
}

// Whether the session is recorded is what matters most on the live view, and no other key
// there begins something that a space would end.
func TestALateSpaceOfAPadCountsOnceOnTheLiveView(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		others  []string
		presses int
		says    string
	}{
		"nothing else":     {nil, 1, ""},
		"the clock":        {[]string{"j"}, 1, ""},
		"a row":            {[]string{"down", "m"}, 1, ""},
		"a bar of a loop":  {[]string{"right", "f"}, 1, ""},
		"the space bar":    {[]string{"space"}, 1, ""},
		"space and a row":  {[]string{"space", "down"}, 1, ""},
		"a row and space":  {[]string{"down", "space"}, 1, ""},
		"the songs opened": {[]string{"enter"}, 0, spaceTooLate},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := withLoop(t, "Am")
			e.late(func() { e.key(c.others...) })
			if got := len(effectsOf[pressRoom](e)); got != c.presses || c.says != "" && e.message() != c.says {
				t.Errorf("%d presses for the session, want %d, and the page says %q, want %q", got, c.presses, e.message(), c.says)
			}
		})
	}
}

func TestALateSpaceOfAPadIsNeverLostSilently(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		key, says string
	}{
		"after another key":   {"up", spaceTooLate},
		"after a take":        {"enter", spaceTooLate},
		"after the space bar": {"space", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := opened(t, withChorus("guitar", "guitar 2")).saving()
			did := 0
			e.late(func() { e.key(c.key); did = len(e.did) })
			if len(e.did) != did || e.message() != c.says {
				t.Errorf("the hit did %v, and the page says %q, want nothing and %q", e.did[did:], e.message(), c.says)
			}
		})
	}
}

// The page of a hit can be gone without a key that did something on it.
func TestALateSpaceOfAPadForAFieldThatClosed(t *testing.T) {
	t.Parallel()
	e := opened(t, withChorus("guitar", "guitar 2")).saving()
	e.key("n")
	did := 0
	e.late(func() { e.key("enter"); did = len(e.did) })
	if len(e.did) != did || e.message() != spaceTooLate {
		t.Errorf("the hit did %v, and the page says %q, want nothing and %q", e.did[did:], e.message(), spaceTooLate)
	}
}

// The line of a hit comes up to 20 ms after it, and then control waits for a harder note.
func TestATapOfAPadCountsAtTheHit(t *testing.T) {
	t.Parallel()
	tapped := func(late ...time.Duration) float64 {
		e := opened(t, withChorus("guitar"))
		for _, each := range late {
			k := keyNamed("b")
			k.page, k.pad, k.at = e.p.id(), true, e.f.now.Add(-each)
			e.carry(e.p.press(e.f, k))
			e.wait(600 * time.Millisecond)
		}
		return e.p.song.view().Spec.Click.BeatsPerMinute
	}
	if got := tapped(20*time.Millisecond, 0); got != 97 {
		t.Errorf("two taps 620 ms apart give %g beats per minute, want 97", got)
	}
	if got := tapped(0, 0); got != 100 {
		t.Errorf("two taps 600 ms apart give %g beats per minute, want 100", got)
	}
	if got := tapped(0, 700*time.Millisecond); got != 100 {
		t.Errorf("a tap from before the last one gives %g beats per minute, want the 100 of before", got)
	}
}

func TestTheHelpHasThePads(t *testing.T) {
	t.Parallel()
	with := func(keys ...recording.PadKey) *recording.Recorder {
		return &recording.Recorder{Spec: recording.RecorderSpec{Screen: &recording.Screen{}, Pads: &recording.Pads{Keys: keys}}}
	}
	usual := with()
	cases := []struct {
		of          *recording.Recorder
		shown, want string
	}{
		{usual, "space", "pad 5"},
		{usual, "← →", "pads 1, 2"},
		{usual, "shift ← →", ""},
		{usual, "↑ ↓", ""},
		{usual, "1 – 4", ""},
		{usual, "B G V", "B pad 3"},
		{with(recording.PadKey{Note: 40, Key: "space"}), "space", "note 40"},
		{with(recording.PadKey{Note: 40, Key: "left"}, recording.PadKey{Note: 41, Key: "right"}), "← →", "notes 40, 41"},
		{with(recording.PadKey{Note: 40, Key: "left", Label: "A1"}, recording.PadKey{Note: 41, Key: "right"}), "← →", "← pad A1, → note 41"},
		{with(recording.PadKey{Note: 40, Key: "space", Label: "5"}, recording.PadKey{Note: 56, Key: "space", Label: "13"}), "space", "pad 5 or 13"},
		{with(recording.PadKey{Note: 40, Key: "space", Label: "5"}, recording.PadKey{Note: 56, Key: "space"}), "space", "pad 5 or note 56"},
		{with(recording.PadKey{Note: 37, Key: "-"}), "− =", "− note 37"},
		{&recording.Recorder{Spec: recording.RecorderSpec{Screen: &recording.Screen{}}}, "space", ""},
		{&recording.Recorder{Spec: recording.RecorderSpec{Pads: &recording.Pads{}}}, "space", ""},
		{nil, "space", ""},
	}
	for _, c := range cases {
		if got := padWords(c.of, c.shown); got != c.want {
			t.Errorf("beside %s, the help has %q, want %q", c.shown, got, c.want)
		}
	}
}

// The pads of most keyboards have the numbers 1 to 8, from the lower left one.
func TestTheUsualPadsHaveTheirNumbers(t *testing.T) {
	t.Parallel()
	for _, pad := range (recording.Pads{}).Mapped() {
		if want := fmt.Sprint(pad.Note - 35); pad.Label != want {
			t.Errorf("the pad of the note %d has the label %q, want %s", pad.Note, pad.Label, want)
		}
	}
}
