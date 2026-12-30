package main

// The keys of the main page: the space bar, the songs, the mutes of the inputs, and
// the way to hear a song that people play along to (songswitch.go). A mute is the
// mixer's own, so the row shows what the mixer reports, and not what somebody
// pressed here.

import (
	"slices"
	"strconv"
)

// mainKeys are the names of the keys that mean something on the main page. The
// letter of a part of a song never takes one of them.
var mainKeys = []string{"space", "enter", "up", "down", "digit", "m", "s", "/", "esc"}

func (p *pages) mainActions(f facts) map[string]action {
	actions := map[string]action{"space": func(facts, keyPress) { p.do(pressRoom{}) }}
	mutable := f.mutableRows()
	if canOpenSongs(f) {
		actions["enter"] = p.openSongs
	}
	if len(mutable) > 1 {
		actions["up"], actions["down"] = p.lightInput(-1), p.lightInput(1)
	}
	if row := p.litInput(f); row != nil {
		actions["digit"] = func(f facts, k keyPress) { p.muteRow(f, mutable[k.row()]) }
		actions["m"] = func(f facts, _ keyPress) { p.muteRow(f, *row) }
	}
	if f.song.phone.mutable() {
		actions["s"] = p.switchSong
	}
	if len(actions) > 1 {
		actions["/"] = p.toggleHelp
	}
	if p.help {
		actions["esc"] = p.toggleHelp
	}
	return actions
}

// canOpenSongs is false while a session is being recorded, because its page is
// this one.
func canOpenSongs(f facts) bool {
	return f.layers() && !f.pressing && (f.room.shown == nil || !f.room.shown.Active())
}

// mutableRows returns the rows that the keys can light and mute.
func (f facts) mutableRows() []inputRow {
	return slices.DeleteFunc(slices.Clone(f.inputs), func(r inputRow) bool { return !r.mutable() })
}

// litInput returns the lit row, which is the first one until somebody moves.
func (p *pages) litInput(f facts) *inputRow {
	if row := f.row(p.input); row != nil && row.mutable() {
		return row
	}
	rows := f.mutableRows()
	if len(rows) == 0 {
		return nil
	}
	return &rows[0]
}

func (p *pages) lightInput(by int) action {
	return func(f facts, _ keyPress) {
		lit, rows := p.litInput(f), f.mutableRows()
		if lit == nil {
			return
		}
		at := slices.IndexFunc(rows, func(r inputRow) bool { return r.name == lit.name })
		p.input = rows[min(max(at+by, 0), len(rows)-1)].name
	}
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

// drawMain returns nil when no key but the space bar does anything. The screen
// then looks as it did before there were pages.
func (p *pages) drawMain(f facts) *picturedPage {
	actions := p.mainActions(f)
	if actions["/"] == nil {
		return nil
	}
	page := &picturedPage{Name: pageMain, Rows: []picturedRow{}, Foot: []picturedHint{}}
	lit := p.litInput(f)
	number := 0
	for _, row := range f.inputs {
		drawn := picturedRow{Kind: rowInput, Name: row.name, Print: []string{row.print()}, Tracks: row.names(), Muted: row.muted()}
		if row.mutable() {
			drawn.Cap = digitCap(number)
			drawn.Lit = row.name == lit.name
			number++
		}
		page.Rows = append(page.Rows, drawn)
	}
	page.hint(actions["enter"] != nil, "enter", "songs")
	page.hint(actions["up"] != nil, "↑ ↓", "input")
	page.hint(actions["m"] != nil, "m", "mute")
	if actions["s"] != nil {
		page.hint(true, "s", f.song.otherWay())
	}
	page.hint(true, "/", "keys")
	if p.help {
		page.explain(f, actions, p.mainHelp(f))
	}
	return page
}

func (p *pages) mainHelp(f facts) []keyWords {
	space := "record the room"
	if f.room.shown != nil && f.room.shown.Active() {
		space = "stop"
	}
	list := []keyWords{
		{"space", "space", space}, {"enter", "enter", "your songs and sessions"}, {"up", "↑ ↓", "select another input"},
		{"digit", digitCaps(p.digits(f)), "mute that input, or hear it"}, {"m", "m", "mute the selected input, or hear it"},
		{"s", "s", "hear the phone at once, or without its parts"},
	}
	if letters := partCaps(f.parts); letters != "" {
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
