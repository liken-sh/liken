package main

// The bar of the chord loop that somebody chose, with ← or →. They type its chord or play it
// on the keyboard. It's a page of its own, as the field of a name is, so a letter of a chord
// never mutes a part. But the space bar still records, because no chord needs it, and a pad
// does what it always does.

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/liken-sh/liken/midi-operator/chord"
	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	// nobodyChooses is how long a bar stays chosen when nobody types or plays.
	nobodyChooses = 10 * time.Second

	leftKey  = 105
	rightKey = 106
	commaKey = 51

	// chosenNotes is how many notes that are over count for an open bar. Two chords have
	// fewer, and with all of them the page would need too long to find the chords.
	chosenNotes = 32
)

// chordField is the chosen bar. Everything that is saved is in the Recorder, so the
// field has only what isn't saved yet.
type chordField struct {
	// bar counts from 0. It's one after the last bar while somebody adds one.
	bar int
	// text has the bar as the Recorder has it, or as somebody typed it so far. typed says
	// which one it is.
	text  string
	typed bool
	// since is when somebody chose the bar. Only what they play after that is for it, and
	// heard is the name of that.
	since time.Time
	heard string
	// used and keyboard are as in nameField.
	used     time.Time
	keyboard int64
}

func (c *chordField) shown() string {
	if c.heard != "" {
		return c.heard
	}
	return c.text
}

// takeHeard makes the chord whose keys are still down the text of the bar.
func (c *chordField) takeHeard() {
	if c.heard != "" {
		c.text, c.typed, c.heard = c.heard, true, ""
	}
}

// goesOnWith reports whether a letter can be the next one of the chord.
func (c *chordField) goesOnWith(letter string) bool {
	name := c.text[strings.LastIndex(c.text, " ")+1:]
	return c.typed && name != "" && chord.Begins(name+letter)
}

// unread returns the part of the text that isn't a chord, and false when all of it is.
func (c *chordField) unread() (string, bool) {
	for _, name := range strings.Fields(c.text) {
		if _, err := chord.Read(name); err != nil {
			return name, true
		}
	}
	return "", false
}

// chooseBar opens the field. → takes the bar that plays, or the first one, and ← the last one.
func (p *pages) chooseBar(by int) action {
	return func(f facts, k keyPress) {
		if k.pad && p.padOpensNoBar(f) {
			p.complain(f, "Stop the clock to choose a bar with a pad, or press ← or → on the computer keyboard")
			return
		}
		loop := p.loopNow(f)
		bar := max(0, placeInLoop(loop, f.clock.heard()))
		if by < 0 {
			bar = max(0, len(loop.Bars)-1)
		}
		p.chooseAt(f, bar)
	}
}

// padOpensNoBar reports whether ← and → open a bar only on the computer keyboard. While the
// clock runs, somebody who hits a pad by mistake would have their next chord in the loop.
func (p *pages) padOpensNoBar(f facts) bool {
	return p.id() == pageMain && p.clockGoes(f) && p.loopNow(f).Learn == nil
}

func (p *pages) chooseAt(f facts, bar int) {
	field := &chordField{bar: bar, since: f.now, used: f.now, keyboard: f.keyboard}
	if bars := p.loopNow(f).Bars; bar < len(bars) {
		field.text = bars[bar]
	}
	p.chords = field
}

// typeChord does what a key does while a bar is chosen, and returns false for one that acts
// on the page. The field is closed then.
func (p *pages) typeChord(f facts, k keyPress) bool {
	field := p.chords
	field.used, p.complaint = f.now, ""
	if k.code == leftKey || k.code == rightKey || k.code == enterKey || k.code == commaKey {
		field.takeHeard()
	}
	switch {
	case k.code == leftKey, k.code == rightKey:
		p.moveBar(f, k.code == rightKey)
	case k.code == backspaceKey:
		p.eraseChord(f, k)
	case k.code == escKey:
		p.chords = nil
	case k.pad, k.code == spaceBar:
		p.closeChords(f)
		return false
	case k.code == enterKey:
		if p.saveBar(f) {
			p.chords = nil
		}
	case k.code == keyCodes["j"] && !field.goesOnWith("j"):
		typed := field.typed
		p.closeChords(f)
		if typed {
			// It can be a mistake, and the next letters would do something else.
			p.numbUntil, p.padClosed = f.now.Add(stillTyping), true
		}
		return false
	default:
		if types, known := printed[k.code]; known {
			letter := types[0]
			if k.shift {
				letter = types[1]
			}
			p.typeLetter(f, letter)
		}
	}
	return true
}

// typeLetter adds a letter, if a chord can go on with it. So nobody has to look for a
// mistake later.
func (p *pages) typeLetter(f facts, letter rune) {
	field := p.chords
	text := field.text
	if field.heard = ""; letter == ',' {
		p.typeComma(f)
		return
	}
	if !field.typed {
		text = ""
	}
	done, name := "", text
	if at := strings.LastIndex(text, " "); at >= 0 {
		done, name = text[:at+1], text[at+1:]
	}
	if (name == "" || strings.HasSuffix(name, "/")) && letter >= 'a' && letter <= 'g' {
		letter += 'A' - 'a'
	}
	next := name + string(letter)
	switch {
	case chord.Begins(next):
		field.text, field.typed = done+next, true
	case name == "":
		p.complain(f, fmt.Sprintf("No chord begins with %q. Type a letter from A to G first, as in Am, F#m7, or C/E", string(letter)))
	default:
		p.complain(f, fmt.Sprintf("There is no chord %q. After the letter come #, b, m, 7, maj7, sus4, or dim, as in Am, F#m7, or C/E", next))
	}
}

// typeComma goes to the middle of the bar. Without a chord before it, the one that goes on
// has the first half.
func (p *pages) typeComma(f facts) {
	field := p.chords
	name, wrong := field.unread()
	switch {
	case wrong:
		p.complain(f, fmt.Sprintf("%q isn't a chord yet. Complete it before the comma", name))
	case strings.Contains(field.text, " "):
		p.complain(f, "A bar has room for two chords. Press → for the next bar")
	case field.text != "":
		field.text, field.typed = field.text+" ", true
	default:
		if before := p.chordBefore(f, field.bar); before != "" {
			field.text, field.typed = before+" ", true
			return
		}
		p.complain(f, "Type the chord of the first half before the comma")
	}
}

// chordBefore returns the chord that goes on into a bar.
func (p *pages) chordBefore(f facts, bar int) string {
	bars := p.loopNow(f).Bars
	for index := min(bar, len(bars)) - 1; index >= 0; index-- {
		if names := strings.Fields(bars[index]); len(names) > 0 {
			return names[len(names)-1]
		}
	}
	return ""
}

// moveBar saves the bar and goes to another one. After the last bar comes a new one.
func (p *pages) moveBar(f facts, right bool) {
	field, bars := p.chords, p.loopNow(f).Bars
	isNew := field.bar >= len(bars)
	empty := strings.TrimSpace(field.text) == ""
	switch {
	case !right && isNew && empty:
		p.chooseAt(f, max(0, len(bars)-1))
	case !right:
		if p.saveBar(f) {
			p.chooseAt(f, max(0, field.bar-1))
		}
	case isNew && empty && len(bars) == 0:
		p.complain(f, "Type a chord for bar 1, as in Am, F#m7, or C/E, or play it")
	case field.bar+1 >= longestLoop:
		if p.saveBar(f) {
			p.chooseAt(f, field.bar)
			p.complain(f, fmt.Sprintf("A loop has room for %d bars", longestLoop))
		}
	case isNew && empty && bars[len(bars)-1] == "":
		p.complain(f, fmt.Sprintf("Bar %d is empty already. Type a chord for bar %d, or press enter", len(bars), len(bars)+1))
	case isNew && empty:
		// The chord before goes on through this one.
		p.writeBars(f, append(slices.Clone(bars), ""))
		p.chooseAt(f, field.bar+1)
	default:
		if p.saveBar(f) {
			p.chooseAt(f, field.bar+1)
		}
	}
}

// eraseChord takes back a letter, and what is saved only when nobody typed. A pad has no
// letters to take back.
func (p *pages) eraseChord(f facts, k keyPress) {
	field, bars := p.chords, p.loopNow(f).Bars
	field.heard = ""
	switch {
	case field.typed && field.text != "" && !k.pad:
		field.text = field.text[:len(field.text)-1]
	case field.typed && field.text != "":
		field.text = ""
	case field.bar >= len(bars):
		p.chooseAt(f, max(0, len(bars)-1))
	case bars[field.bar] != "" && len(bars) > 1:
		next := slices.Clone(bars)
		next[field.bar] = ""
		p.writeBars(f, next)
		field.text, field.typed = "", false
	case field.bar == len(bars)-1:
		p.writeBars(f, bars[:len(bars)-1])
		p.chooseAt(f, max(0, field.bar-1))
		if len(bars) == 1 {
			p.chords.text = ""
		}
	default:
		p.complain(f, "Only the last bar can be removed. In this one, the chord before goes on")
	}
}

// saveBar writes what somebody typed. It returns false for something that isn't a
// chord, and says so.
func (p *pages) saveBar(f facts) bool {
	field := p.chords
	if !field.typed {
		return true
	}
	if name, wrong := field.unread(); wrong {
		p.complain(f, fmt.Sprintf("%q isn't a chord yet. Go on typing, or press backspace", name))
		return false
	}
	bars, bar := slices.Clone(p.loopNow(f).Bars), strings.Join(strings.Fields(field.text), " ")
	switch {
	case field.bar < len(bars):
		if bars[field.bar] == bar {
			return true
		}
		bars[field.bar] = bar
	case bar == "":
		return true
	default:
		bars = append(bars, bar)
	}
	p.writeBars(f, bars)
	return true
}

// writeBars changes the bars. When their number changes while the clock runs, the bar that
// plays keeps its place, so the band doesn't jump.
func (p *pages) writeBars(f facts, bars []string) {
	loop, heard := p.loopNow(f), f.clock.heard()
	if len(bars) != len(loop.Bars) && heard.goes() && heard.bar >= 1 && heard.run != "" {
		at := placeInLoop(loop, heard)
		if at < 0 || at >= len(bars) {
			at = 0
		}
		loop.Begins = &recording.LoopBegin{StartAt: heard.run, Bar: heard.bar - at}
	}
	if len(bars) == 0 || !slices.ContainsFunc(bars, func(bar string) bool { return bar != "" }) {
		loop = recording.Loop{Learn: loop.Learn}
		bars = nil
	}
	loop.Bars = bars
	p.writeLoop(loop)
}

// closeChords closes the field for something else, and saves what is a chord by then.
func (p *pages) closeChords(f facts) {
	p.chords.takeHeard()
	if name, wrong := p.chords.unread(); p.chords.typed && wrong {
		p.complain(f, fmt.Sprintf("%q isn't saved: it isn't a chord yet", name))
	} else {
		p.saveBar(f)
	}
	p.chords = nil
}

// followChords hears a chord for the chosen bar, and closes the field when nobody uses it any
// more.
func (p *pages) followChords(f facts) {
	field := p.chords
	switch {
	case field == nil:
		return
	case f.clock.wanted == nil || p.id() != pageChords || p.loopNow(f).Learn != nil || field.bar > len(p.loopNow(f).Bars):
		p.chords = nil
		return
	case f.keyboardLost || f.keyboard != field.keyboard:
		p.closeChords(f)
		return
	}
	p.hearChosen(f)
	if p.chords == field && f.now.Sub(field.used) >= nobodyChooses {
		p.closeChords(f)
		// Somebody can still be typing, and X or a letter of a part would do something else.
		// The space bar and the pads work at once.
		p.numbUntil, p.padClosed = f.now.Add(stillTyping), true
	}
}

// hearChosen takes the chord that somebody plays into the bar. It counts when all of its keys
// are up again, or when the next chord is down. A melody changes nothing.
func (p *pages) hearChosen(f facts) {
	field := p.chords
	if f.played == nil {
		return
	}
	notes := field.newest(f.played())
	if len(notes) == 0 {
		return
	}
	next, until := f.now, len(notes)
	if at, follows := nextChordAt(notes); follows {
		next, until = notes[at].start, at
	}
	name, held := nameTogether(notes[:until], next)
	down := until == len(notes) && slices.ContainsFunc(notes, func(each playedKey) bool { return each.down })
	if !held {
		if field.heard = ""; !down {
			field.since = f.now
		}
		return
	}
	field.used, field.heard = f.now, name
	if down {
		return
	}
	if f.clock.heard().goes() {
		// Otherwise everything that somebody plays over the loop would go into it.
		p.closeChords(f)
		return
	}
	field.takeHeard()
	if p.moveBar(f, true); p.chords != nil {
		p.chords.since = next
	}
}

// newest returns the notes for the bar in their order: all that sound, and the last ones that
// are over.
func (c *chordField) newest(notes []playedKey) []playedKey {
	notes = slices.DeleteFunc(notes, func(each playedKey) bool { return each.start.Before(c.since) })
	slices.SortFunc(notes, func(a, b playedKey) int { return a.start.Compare(b.start) })
	over := 0
	for _, each := range notes {
		if !each.down {
			over++
		}
	}
	return slices.DeleteFunc(notes, func(each playedKey) bool {
		if each.down {
			return false
		}
		over--
		return over >= chosenNotes
	})
}

// nameTogether names some notes, and returns false when they are no chord. until is when the next
// chord began.
func nameTogether(notes []playedKey, until time.Time) (string, bool) {
	name, lasted := chordIn(notes, notes[0].start, until)
	return name, lasted >= surelyHeld && severalNotes(notes)
}

// nextChordAt returns the first note of the chord after the first one: most keys of the
// first one are up, and new ones are down. The keys of one chord come close together, so it
// begins after the longest pause.
func nextChordAt(notes []playedKey) (at int, follows bool) {
	var longest time.Duration
	for index := 1; index < len(notes); index++ {
		// Notes that were over before are a melody above the chord.
		up, sounded := 0, 0
		for _, each := range notes[:index] {
			if each.end.Before(notes[index].start) {
				continue
			}
			if sounded++; !each.down {
				up++
			}
		}
		pause := notes[index].start.Sub(notes[index-1].start)
		if sounded > 0 && 2*up <= sounded || pause <= longest {
			continue
		}
		if _, held := nameTogether(notes[:index], notes[index].start); held {
			at, follows, longest = index, true, pause
		}
	}
	return at, follows
}

func severalNotes(keys []playedKey) bool {
	return slices.ContainsFunc(keys, func(each playedKey) bool { return each.key%12 != keys[0].key%12 })
}

func (p *pages) chordFoot(f facts, page *picturedPage) {
	page.Foot = []picturedHint{}
	page.hint(true, "enter", "save")
	page.hint(p.chords.shown() != "" || len(p.loopNow(f).Bars) > 0, "backspace", "erase")
	page.hint(true, "← →", "save, and another bar")
	page.hint(true, "esc", "cancel")
}
