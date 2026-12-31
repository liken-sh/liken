package main

// The keys of the live view: the space bar, the songs, the mutes of the inputs, and
// the way to hear a song that people play along to (songswitch.go). A mute is the
// mixer's own, so the row shows what the mixer reports, and not what somebody
// pressed here.

import (
	"slices"
	"strconv"
)

// mainKeys are the names of the keys that mean something on the live view. The
// letter of a part of a song never takes one of them.
var mainKeys = []string{"space", "enter", "up", "down", "digit", "m", "s", "/", "esc"}

// clockKeys are the ones that come before a part of a song too when the Recorder
// has a clock.
var clockKeys = []string{"j", "l", "[", "]"}

func (p *pages) mainActions(f facts) map[string]action {
	actions := map[string]action{"space": func(facts, keyPress) { p.do(pressRoom{}) }}
	rows := f.mainRows()
	if canOpenSongs(f) {
		actions["enter"] = p.openSongs
	}
	if len(rows) > 1 {
		actions["up"], actions["down"] = p.lightRow(-1), p.lightRow(1)
	}
	if len(rows) > 0 {
		actions["digit"] = func(f facts, k keyPress) {
			if row, there := p.numberedRow(f, k.row()); there {
				p.muteMain(f, row)
			}
		}
	}
	if lit := p.litRow(rows); lit >= 0 {
		actions["m"] = func(f facts, _ keyPress) { p.muteMain(f, rows[lit]) }
	}
	if f.song.phone.mutable() {
		actions["s"] = p.switchSong
	}
	p.clockActions(f, actions)
	if len(actions) > 1 {
		actions["/"] = p.toggleHelp
	}
	if p.help {
		actions["esc"] = p.toggleHelp
	}
	return actions
}

// rowWord is what the hints call a row.
func (f facts) rowWord() string {
	if len(f.clock.sequencers) > 0 {
		return "row"
	}
	return "input"
}

// canOpenSongs is false while a session is being recorded, because its page is
// this one.
func canOpenSongs(f facts) bool {
	return f.layers() && !f.pressing && (f.room.shown == nil || !f.room.shown.Active())
}

// litRow returns the place of the lit row, which is the first one until somebody
// moves, and -1 without any. When a selected Sequencer is gone, none is lit, because M
// would mute something else.
func (p *pages) litRow(rows []mainRow) int {
	lit := slices.IndexFunc(rows, func(r mainRow) bool {
		if p.sequencer != "" {
			return r.sequencer != nil && r.sequencer.Metadata.Name == p.sequencer
		}
		return r.input != nil && r.input.id() == p.input
	})
	if lit < 0 && p.sequencer == "" && len(rows) > 0 {
		return 0
	}
	return lit
}

func (p *pages) lightRow(by int) action {
	return func(f facts, _ keyPress) {
		rows := f.mainRows()
		next := rows[min(max(p.litRow(rows)+by, 0), len(rows)-1)]
		p.input, p.sequencer = "", ""
		if next.input != nil {
			p.input = next.input.id()
		} else {
			p.sequencer = next.sequencer.Metadata.Name
		}
	}
}

func (p *pages) muteMain(f facts, row mainRow) {
	if row.sequencer != nil {
		p.muteSequencer(*row.sequencer)
		return
	}
	p.muteRow(f, *row.input)
}

// muteRow mutes every input of a row, or none of them when all are muted.
func (p *pages) muteRow(f facts, row inputRow) {
	if why := row.unsafe(); why != "" {
		p.complain(f, why)
		return
	}
	p.mute(row.tracks, row.mutedNext())
}

// mute asks each Mixer once for all of its inputs. Two tracks can be one input,
// such as the two sides of an aux input.
func (p *pages) mute(tracks []inputTrack, muted bool) {
	var commands []muteInputs
	for _, track := range tracks {
		at := slices.IndexFunc(commands, func(m muteInputs) bool { return m.Mixer == track.mixer })
		if at < 0 {
			at = len(commands)
			commands = append(commands, muteInputs{Mixer: track.mixer, Muted: muted})
		}
		if !slices.Contains(commands[at].Inputs, track.input) {
			commands[at].Inputs = append(commands[at].Inputs, track.input)
		}
	}
	for _, command := range commands {
		p.do(command)
	}
}

// drawMain returns nil when no key but the space bar does anything and nobody finds chords.
// The screen then looks as it did before there were pages.
func (p *pages) drawMain(f facts) *picturedPage {
	actions := p.mainActions(f)
	if actions["/"] == nil && f.chords == nil {
		return nil
	}
	page := &picturedPage{Name: pageMain, Rows: []picturedRow{}, Foot: []picturedHint{}}
	rows, numbers := f.mainRows(), p.numbered(f)
	lit := p.litRow(rows)
	for _, row := range f.allMainRows() {
		cap := ""
		if number := slices.Index(numbers, row.id()); number >= 0 {
			cap = digitCap(number)
		}
		isLit := lit >= 0 && rows[lit].id() == row.id()
		if row.sequencer != nil {
			page.Rows = append(page.Rows, p.sequencerRow(f, *row.sequencer, cap, isLit))
			continue
		}
		drawn := picturedRow{Kind: rowInput, Name: row.input.name, Print: []string{row.input.print()}, Tracks: row.input.names(), Muted: row.input.muted(), Lit: isLit}
		if row.input.mutable() {
			drawn.Cap = cap
		}
		page.Rows = append(page.Rows, drawn)
	}
	if f.clock.wanted != nil {
		page.Tempo = clockWordsOf(f.clock.tempo())
	}
	if page.Clock = p.drawClock(f); page.Clock != nil {
		page.Tempo = ""
	}
	// Beside the chords of a song, everybody reads the tempo of a clock that stands as the
	// one of the song. The keys change it only while the clock runs.
	if page.Loop = p.drawLoop(f); page.Loop != nil && page.Loop.Name != "" {
		page.Tempo = ""
	}
	if p.chords != nil {
		p.chordFoot(f, page)
		return page
	}
	page.hint(actions["enter"] != nil, "enter", "songs")
	if loop := p.loopNow(f); loop.Learn != nil {
		teachingFoot(page, *loop.Learn, actions)
	} else {
		p.mainFoot(f, page, actions)
	}
	page.hint(actions["/"] != nil, "/", "keys")
	if p.help {
		page.explain(f, actions, p.mainHelp(f))
		for index := range page.Help {
			if page.Help[index].Keys == "← →" && p.padOpensNoBar(f) {
				page.Help[index].Pad = ""
			}
		}
	}
	return page
}

func (p *pages) mainFoot(f facts, page *picturedPage, actions map[string]action) {
	if runs := actions["b"] != nil; runs {
		page.hint(true, "− =", "tempo")
		does := "tap"
		if len(p.clock.taps) == 1 && p.clock.tapping(f.now) {
			does = "tap again"
		}
		page.hint(true, "b", does)
		page.hint(true, "r", meterOf(f.clock.tempo()))
	} else {
		page.hint(actions["up"] != nil, "↑ ↓", f.rowWord())
		// While the clock runs, only the list of all keys has room for it.
		page.hint(actions["l"] != nil, "l", "loop")
		page.hint(actions["m"] != nil, "m", "mute")
	}
	if actions["s"] != nil {
		page.hint(true, "s", f.song.otherWay())
	}
	p.clockFoot(f, page, actions)
}

func (p *pages) mainHelp(f facts) []keyWords {
	space := "record the room"
	if f.room.shown != nil && f.room.shown.Active() {
		space = "stop"
	}
	row := f.rowWord()
	list := []keyWords{
		{"space", "space", space}, {"enter", "enter", "your songs and sessions"}, {"up", "↑ ↓", "select another " + row},
		{"digit", digitCaps(p.digits(f)), "mute that " + row + ", or hear it"}, {"m", "m", "mute the selected " + row + ", or hear it"},
		{"s", "s", "hear the phone at once, or without its parts"},
	}
	list = append(list, p.clockHelp(f)...)
	if letters := partCaps(p.partsOn(f)); letters != "" {
		list = append(list, keyWords{"", letters, "a part of the song that plays"})
	}
	return list
}

// digitCap returns the key of a row, such as 1, 0 for the tenth, and ⇧1 for the
// eleventh. A row after the twentieth has none.
func digitCap(row int) string {
	digit := strconv.Itoa((row + 1) % 10)
	switch {
	case row < 10:
		return digit
	case row < 20:
		return "⇧" + digit
	}
	return ""
}

// digitCaps returns the keys of some rows as the help prints them.
func digitCaps(rows []int) string {
	last := 0
	if len(rows) > 0 {
		last = rows[len(rows)-1]
	}
	switch {
	case last == 0:
		return "1"
	case last < 10:
		return "1 – " + digitCap(last)
	case last == 10:
		return "1 – 0 shift 1"
	}
	return "1 – 0 shift 1 – " + strconv.Itoa((last+1)%10)
}
