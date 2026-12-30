package main

// The field in which somebody types a name of a song, a session, or a layer. No
// field opens while anything runs or waits, so the space bar can type in it. It
// never outlives the person who typed: nothing is saved unless they press enter.
//
// Somebody can type a password by mistake. So the kernel sends the characters only
// while a field is open, and nothing that was typed goes into a log.

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	backspaceKey = 14
	enterKey     = 28
	escKey       = 1

	// longestName is the limit of layers[].name in the CRD.
	longestName = 63

	// nobodyTypes is how long a field stays open without a key.
	nobodyTypes = 30 * time.Second

	// stillTyping is how long no key works after a field that closed by itself.
	// Somebody can still be typing, and an x throws a take away.
	stillTyping = 2 * time.Second
)

// printed has what each key types on a US keyboard, without shift and with it.
var printed = printedKeys()

func printedKeys() map[uint16][2]rune {
	rows := []struct {
		first          uint16
		plain, shifted string
	}{
		{2, "1234567890-=", "!@#$%^&*()_+"},
		{16, "qwertyuiop[]", "QWERTYUIOP{}"},
		{30, "asdfghjkl;'`", "ASDFGHJKL:\"~"},
		{43, "\\zxcvbnm,./", "|ZXCVBNM<>?"},
		{spaceBar, " ", " "},
	}
	keys := map[uint16][2]rune{}
	for _, row := range rows {
		for index, plain := range []rune(row.plain) {
			keys[row.first+uint16(index)] = [2]rune{plain, []rune(row.shifted)[index]}
		}
	}
	return keys
}

// fieldKeys are the keys that the kernel sends while a field is open. The space
// bar and the shift keys always come too (keyMask).
func fieldKeys() []uint16 {
	codes := []uint16{backspaceKey, enterKey, escKey}
	for code := range printed {
		if code != spaceBar {
			codes = append(codes, code)
		}
	}
	slices.Sort(codes)
	return codes
}

// nameField is an open field.
type nameField struct {
	// row is the layer in an open song, and otherwise the uid of a song or of a
	// session in the list.
	row  string
	text string
	// used is when somebody pressed the last key, and keyboard which one it was
	// (facts.keyboard).
	used     time.Time
	keyboard int64
}

func (p *pages) openField(f facts, row, text string) {
	p.field = &nameField{row: row, text: text, used: f.now, keyboard: f.keyboard}
}

// typeKey does what a key does in the field.
func (p *pages) typeKey(f facts, k keyPress) {
	field := p.field
	field.used = f.now
	switch k.code {
	case enterKey:
		p.field = nil
		p.saveName(f, field.row, strings.TrimSpace(field.text))
	case escKey:
		p.field = nil
	case backspaceKey:
		_, last := utf8.DecodeLastRuneInString(field.text)
		field.text = field.text[:len(field.text)-last]
	default:
		if types, known := printed[k.code]; known && utf8.RuneCountInString(field.text) < longestName {
			letter := types[0]
			if k.shift {
				letter = types[1]
			}
			field.text += string(letter)
		}
	}
}

// saveName gives a row its new name. Without one, the row gets back the one that it
// has by itself.
func (p *pages) saveName(f facts, row, name string) {
	if s := p.song; s != nil {
		song := s.view()
		layer := layerIn(song, row)
		if layer == nil {
			return
		}
		if name == "" {
			name = p.automaticName(f, song, *layer)
		}
		if name != "" && name != layer.Name {
			s.edit(f, nameLayer(row, name))
		}
		return
	}
	list := p.choices(f)
	at := slices.IndexFunc(list, func(c songChoice) bool { return c.uid == row })
	if at < 0 {
		return
	}
	switch chosen := list[at]; {
	case chosen.song != nil && chosen.song.Spec.Title != name:
		// The song stays closed, so this is a change that a closed song still has.
		held := p.takeUp(f, *chosen.song)
		held.edit(f, nameSong(name))
		p.leaving = append(p.leaving, held)
	case chosen.session != nil && name != "":
		p.openSession(f, *chosen.session)
		p.song.edit(f, nameSong(name))
	}
}

// automaticName returns the name that a layer gets from its input.
func (p *pages) automaticName(f facts, song *recording.Song, layer recording.Layer) string {
	take := song.Take(layer.Take)
	if take == nil {
		return ""
	}
	return layerName(song, f.inputOf(take.Inputs), layer.ID)
}

// checkField closes the field when nobody types any more, or when its keyboard or
// its row is gone.
func (p *pages) checkField(f facts) {
	field := p.field
	if field == nil {
		return
	}
	switch {
	case f.keyboardLost:
		// The page says that it is gone.
		p.dropField(f, "")
	case f.keyboard != field.keyboard:
		p.dropField(f, "Name not saved: the keyboard was disconnected")
	case !p.hasRow(f, field.row):
		p.dropField(f, "Name not saved: the page changed")
	case f.now.Sub(field.used) >= nobodyTypes:
		p.dropField(f, "Name not saved: nothing was typed for 30 seconds")
	}
}

func (p *pages) dropField(f facts, why string) {
	p.field, p.numbUntil, p.padClosed = nil, f.now.Add(stillTyping), false
	if why != "" {
		p.complain(f, why)
	}
}

func (p *pages) hasRow(f facts, row string) bool {
	switch {
	case p.song != nil:
		return p.song.run == nil && p.song.pending == nil && layerIn(p.song.heardSong(), row) != nil
	case p.open == pageSongs:
		return slices.ContainsFunc(p.choices(f), func(c songChoice) bool { return c.uid == row })
	}
	return false
}

// nameLayerAction opens the field for the lit layer. A name from its input isn't
// worth correcting, so the field is empty then.
func (p *pages) nameLayerAction(f facts, actions map[string]action) {
	s := p.song
	song := s.heardSong()
	lit := layerIn(song, s.lit)
	if lit == nil || s.run != nil {
		return
	}
	actions["n"] = func(f facts, _ keyPress) {
		text := lit.Name
		if take := song.Take(lit.Take); take != nil && namedAfter(lit.Name, f.inputOf(take.Inputs)) {
			text = ""
		}
		p.openField(f, lit.ID, text)
	}
}

// typed shows the field in the row of its name.
func (p *pages) typed(row *picturedRow, id string) {
	if p.field == nil || p.field.row != id {
		return
	}
	if p.field.text != row.Name {
		row.Print = append([]string{"now " + row.Name}, row.Print...)
	}
	row.Name, row.Typing, row.Lit, row.Caps = p.field.text, true, true, nil
}

func (p *pages) fieldFoot(page *picturedPage) {
	page.Foot = []picturedHint{}
	page.hint(true, "enter", "save")
	page.hint(p.field.text != "", "backspace", "erase")
	page.hint(true, "esc", "cancel")
}

// fieldHeader says what the space bar does, because it records on every other page.
func fieldHeader() *picturedHeader {
	return &picturedHeader{State: "Naming", Fact: "The space bar types. It doesn't record"}
}
