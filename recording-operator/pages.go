package main

// The page that is open, and what each key does on it. Everything here only
// decides: facts and a key go in, and effects and the page for the screen come
// out (pagefacts.go, effects.go, pagepicture.go). A page has one list of what can
// be done now (actions), and the keys that the kernel sends, the foot of the
// page, and a press all come from it. So a key that the page doesn't show does
// nothing.

import (
	"slices"
	"time"
)

const (
	// noteTime is how long a complaint stays without another key.
	noteTime = 30 * time.Second

	// twicePressed is the time in which a second space bar is a mistake.
	twicePressed = 700 * time.Millisecond

	// endedAlone is how long the space bar does nothing after something ended by
	// itself. Somebody who wanted to stop it presses a little late, and would
	// start another take.
	endedAlone = 2 * time.Second
)

// pages is the state of the page. Only the loop of control uses it.
type pages struct {
	// open is empty on the live view.
	open string
	help bool
	// input is the first track of the lit row of the live view, and choice the lit row of the
	// songs, by its uid. Both are empty until somebody lights one.
	input  string
	choice string
	// sequencer is the lit Sequencer of the live view. An input is lit while it is
	// empty.
	sequencer string
	clock     roomClock
	// numbers has the rows of the live view by their digits (mainrows.go).
	numbers rowNumbers
	song    *openedSong
	// field is the name that somebody types, and nil without one. After one that
	// closed by itself, no key works until numbUntil.
	field     *nameField
	numbUntil time.Time
	// padClosed means that a pad closed the last field.
	padClosed bool
	// chords is the bar of the chord loop that somebody chose, and nil without one
	// (loopfield.go). taught is the loop that they teach, and teachesAt when L works
	// again (loopteach.go).
	chords    *chordField
	taught    *taught
	teachesAt time.Time
	// deafSince is when the last input went away from somebody who teaches, and late has the
	// loop whose last chords can still get a name.
	deafSince time.Time
	late      *lateChords
	saving    loopSaving
	// leaving has the songs that somebody closed before every take was written.
	leaving []*openedSong

	// note stands beside the clock until the next key, and complaint at the
	// foot.
	note           string
	complaint      string
	complaintUntil time.Time
	// saidLate means that the page said that layers can be late.
	saidLate bool

	deafUntil time.Time
	held      heldKey
	// actedAt is when somebody pressed the last key that did something, and spacedAt the
	// last space bar.
	actedAt, spacedAt time.Time

	ears ears
	// heard is the input that somebody played last, and heardAt is when the
	// levels came that the page has used.
	heard   string
	heardAt time.Time
	idle    idleSong
	// ended is the Recording that somebody ended here. The watch shows it a
	// moment later.
	ended string
	// unwanted is the name of a Recording that was asked for, and whose song
	// somebody closed before it was there.
	unwanted string
	// quieted is the last run that got a stop.
	quieted string
	// lastNumber keeps the runs, the loads, and the writes apart.
	lastNumber int64

	effects []effect
}

// spaceTooLate is for a hit that nobody else would hear of: somebody can believe that the
// recording began.
const spaceTooLate = "The hit of the pad for space came too late, so it did nothing. The top says what space does now"

// action is what a key does now.
type action func(f facts, k keyPress)

// number returns a number that this program and the ones before it never used.
func (p *pages) number(f facts) int64 {
	p.lastNumber = max(p.lastNumber+1, f.now.UnixMilli())
	return p.lastNumber
}

func (p *pages) do(e effect) {
	if command, is := e.(playerCommand); is && command.Do == playStop {
		p.quieted = command.Run
	}
	p.effects = append(p.effects, e)
}

func (p *pages) complain(f facts, text string) {
	p.complaint, p.complaintUntil = text, f.now.Add(noteTime)
}

// id names the page for the queue of the keys. An open field is a page of its own,
// so a letter for a name never acts on a song.
func (p *pages) id() string {
	if p.field != nil {
		return p.pageID() + " name " + p.field.row
	}
	if p.chords != nil && p.pageID() == pageMain {
		return pageChords
	}
	return p.pageID()
}

func (p *pages) pageID() string {
	switch {
	case p.song != nil:
		return pageSong + " " + p.song.name
	case p.open == pageSongs:
		return pageSongs
	}
	return pageMain
}

// press does what a key does on the page that was open when somebody pressed
// it.
func (p *pages) press(f facts, k keyPress) []effect {
	if (k.code == spaceBar || k.pad && k.code == keyCodes["j"]) && (k.page == pageMain || k.page == pageChords) && (p.id() == pageMain || p.id() == pageChords) {
		// They do the same with an open bar and without one, and the bar can close by itself.
		// On the computer keyboard, J can be a letter of a chord.
		k.page = p.id()
	}
	late := k.pad && k.at.Before(p.actedAt)
	if late && k.code == spaceBar && !p.spacedAt.Before(k.at) {
		// Somebody pressed space since, because the hit did nothing yet.
		return p.settle(f)
	}
	if k.page != p.id() {
		if k.pad && k.code == spaceBar {
			p.complain(f, spaceTooLate)
		}
		return nil
	}
	if late && (k.code != spaceBar || p.pageID() != pageMain) {
		// The hit waited in the network, and somebody pressed a key since. It was for
		// what the page showed before that, and could end what the key began. On the live
		// view no other key begins what space ends, so there it still counts.
		if k.code == spaceBar {
			p.complain(f, spaceTooLate)
		}
		return p.settle(f)
	}
	p.idle.used(f.now)
	naming := p.field != nil
	p.clock.usedAt = f.now
	p.checkField(f)
	p.followChords(f)
	if k.pad && naming {
		// Nobody types with a pad.
		if k.code != spaceBar {
			return p.settle(f)
		}
		p.dropField(f, "")
		p.padClosed = true
	}
	// A pad is never the next letter of a name, and the space bar has to end what a pad
	// began.
	if !k.pad && f.now.Before(p.numbUntil) && !(k.code == spaceBar && p.padClosed) {
		return p.settle(f)
	}
	if k.repeat && !p.goesOn(f, k.code) {
		return p.settle(f)
	}
	if !k.repeat {
		p.held = heldKey{code: k.code, pause: firstPause}
	}
	if p.field != nil {
		p.typeKey(f, k)
		return p.settle(f)
	}
	lost := ""
	if p.chords != nil {
		if p.typeChord(f, k) {
			p.actedAt = k.when(f.now)
			return p.settle(f)
		}
		lost = p.complaint
	}
	name := keyNames[k.code]
	if part := p.partOn(f, k.code); part != "" {
		p.do(flipPart{Name: part})
		return p.settle(f)
	}
	act := p.actions(f)[name]
	if act == nil || name == "digit" && !slices.Contains(p.digits(f), k.row()) {
		return p.settle(f)
	}
	if !k.repeat {
		p.actedAt = k.when(f.now)
		if name == "space" {
			p.spacedAt = p.actedAt
		}
	}
	p.note, p.complaint = "", lost
	if name != "space" {
		p.deafUntil = time.Time{}
	}
	if name != "/" && name != "esc" {
		p.help = false
	}
	if name != "/" && name != "delete" && p.song != nil {
		p.song.forgetRemoved()
	}
	act(f, k)
	return p.settle(f)
}

// partOn returns the part of a song that a key takes out or brings back now. The
// keys of the clock come first, and no letter is a part while the clock runs.
func (p *pages) partOn(f facts, code uint16) string {
	name := keyNames[code]
	if p.id() != pageMain || slices.Contains(mainKeys, name) || f.clock.wanted != nil && slices.Contains(clockKeys, name) || p.clockGoes(f) {
		return ""
	}
	return f.parts[code]
}

// partsOn returns the parts whose letters do something now.
func (p *pages) partsOn(f facts) map[uint16]string {
	parts := map[uint16]string{}
	for code := range f.parts {
		if name := p.partOn(f, code); name != "" {
			parts[code] = name
		}
	}
	return parts
}

// goesOn reports whether a repeat of the kernel counts, for a key that somebody
// holds. In a field, only backspace goes on, as fast as in any other program.
func (p *pages) goesOn(f facts, code uint16) bool {
	if p.field != nil {
		return code == backspaceKey && p.held.code == code
	}
	if p.chords != nil {
		// Only the letters go fast. Otherwise a held key would empty the whole loop.
		return code == backspaceKey && p.held.code == code && p.chords.typed && p.chords.text != ""
	}
	return repeatingKeys[code] && p.held.goesOn(f.now, code, p.quickest())
}

// tick follows the player, the recorder, and the levels. control calls it for
// everything new, and when due says so.
func (p *pages) tick(f facts) []effect {
	if !f.now.Before(p.complaintUntil) {
		p.complaint = ""
	}
	p.keepNumbers(f)
	p.followClock(f)
	p.followSaving(f)
	p.followTeaching(f)
	p.followChords(f)
	if !f.asksForLayers() {
		if p.song != nil {
			p.closeSong(f)
		}
		p.open = pageMain
		p.checkField(f)
		return p.settle(f)
	}
	p.restore(f)
	p.quiet(f)
	levels, lasted := p.newLevels(f)
	if p.song != nil {
		p.song.refresh(f)
		p.beginLate(f)
		p.follow(f, levels, lasted)
	}
	p.endIdle(f, levels)
	p.checkField(f)
	return p.settle(f)
}

// settle adds what follows from the new state, and returns the effects.
func (p *pages) settle(f facts) []effect {
	if p.song != nil {
		commands := p.effects
		p.effects = nil
		p.tellPlayer(f)
		// A run plays what is loaded, so the load comes first.
		p.effects = append(p.effects, commands...)
		p.song.write(p, f)
	}
	for _, song := range p.leaving {
		song.write(p, f)
	}
	p.leaving = slices.DeleteFunc(p.leaving, func(s *openedSong) bool { return len(s.waiting) == 0 })
	out := p.effects
	p.effects = nil
	return out
}

// newLevels returns the levels that no tick had, and the time that they stand
// for. It also learns how loud a quiet input is.
func (p *pages) newLevels(f facts) ([]heardLevel, time.Duration) {
	if !f.levelsKnown() || !f.levelsAt.After(p.heardAt) {
		return nil, 0
	}
	lasted := min(f.levelsAt.Sub(p.heardAt), 100*time.Millisecond)
	p.heardAt = f.levelsAt
	if taking := p.song != nil && p.song.taking(); !taking {
		p.ears.hear(f.now, f.levels, p.song != nil && p.song.run != nil)
		p.hearSomebody(f)
	}
	return f.levels, lasted
}

// hearSomebody remembers the input that somebody plays between the takes. The
// row of the new layer has its name.
func (p *pages) hearSomebody(f facts) {
	loudest := surelyPlayed
	for _, level := range f.levels {
		if f.clock.isBySequencer(level.name) {
			continue
		}
		at := slices.IndexFunc(f.inputs, func(r inputRow) bool { return !r.backing && r.has(level.name) })
		if at >= 0 && level.peak > loudest {
			loudest, p.heard = level.peak, f.inputs[at].name
		}
	}
}

// keys returns the keys that do something now, for the kernel.
func (p *pages) keys(f facts) []uint16 {
	if p.field != nil {
		return fieldKeys()
	}
	actions := p.actions(f)
	var codes []uint16
	if p.chords != nil {
		codes = append(fieldKeys(), leftKey, rightKey)
	}
	for code, name := range keyNames {
		if name != "digit" && name != "space" && actions[name] != nil && !slices.Contains(codes, code) {
			codes = append(codes, code)
		}
	}
	for _, row := range p.digits(f) {
		if code := uint16(firstDigit + row%10); !slices.Contains(codes, code) {
			codes = append(codes, code)
		}
	}
	if p.id() == pageMain {
		for code := range f.parts {
			if p.partOn(f, code) != "" && !slices.Contains(codes, code) {
				codes = append(codes, code)
			}
		}
	}
	slices.Sort(codes)
	return codes
}

// digits returns the rows that a digit can mute, from 0 to 19. A layer that
// somebody just deleted has no number, and on the live view a row that nobody can
// mute.
func (p *pages) digits(f facts) []int {
	var rows []int
	switch {
	case p.song != nil:
		if p.deaf(f) || p.field != nil {
			return nil
		}
		for index, layer := range p.song.shownLayers() {
			if !layer.Deleted {
				rows = append(rows, index)
			}
		}
	case p.open == pageSongs:
	default:
		for number := range p.numbered(f) {
			if _, there := p.numberedRow(f, number); there {
				rows = append(rows, number)
			}
		}
	}
	return slices.DeleteFunc(rows, func(row int) bool { return row >= 20 })
}

// actions returns what each key does now, by its name. In an open field, every key
// types.
func (p *pages) actions(f facts) map[string]action {
	switch {
	case p.field != nil:
		return map[string]action{}
	case p.song != nil:
		return p.songActions(f)
	case p.open == pageSongs:
		return p.songsActions(f)
	}
	return p.mainActions(f)
}

func (p *pages) toggleHelp(facts, keyPress) { p.help = !p.help }

// heldKey slows down a key that somebody holds, and lets it get faster.
type heldKey struct {
	code  uint16
	pause time.Duration
	next  time.Time
}

const (
	firstPause        = 260 * time.Millisecond
	shortPause        = 55 * time.Millisecond
	shortPauseRunning = 180 * time.Millisecond
)

// goesOn reports whether a repeat of the kernel counts.
func (h *heldKey) goesOn(now time.Time, code uint16, shortest time.Duration) bool {
	if h.code != code || now.Before(h.next) {
		return false
	}
	h.pause = max(shortest, h.pause*93/100)
	h.next = now.Add(h.pause)
	return true
}

// quickest is slower while a song plays, because each step is a jump of the
// player.
func (p *pages) quickest() time.Duration {
	if p.song != nil && p.song.run != nil {
		return shortPauseRunning
	}
	return shortPause
}
