package subtitletracks

// The text of one block in each form that a track stores it, as the plain
// lines a person reads. SubRip keeps its few tags, because a SubRip file has
// the same ones.

import (
	"bytes"
	"encoding/binary"
	"strings"
	"unicode/utf16"
)

type textFormat int

const (
	formatSubRip textFormat = iota
	formatSubStation
	formatTimedText
)

func (f textFormat) text(data []byte) string {
	switch f {
	case formatSubStation:
		return tidy(subStationText(beforeZero(data)))
	case formatTimedText:
		return tidy(timedText(data))
	}
	return tidy(beforeZero(data))
}

// The bytes before the first zero byte. Some muxers leave a zero byte and old
// bytes after the text of a block, and FFmpeg stops at the zero too.
func beforeZero(data []byte) string {
	text, _, _ := bytes.Cut(data, []byte{0})
	return string(text)
}

var lineEnds = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// The lines of a text with no blank one among them, because a blank line ends
// a cue in a SubRip file. The answer is a string of its own, and never a part
// of the block, because a block of a megabyte can hold one word.
func tidy(text string) string {
	text = strings.ToValidUTF8(text, "\uFFFD")
	text = lineEnds.Replace(text)
	var lines strings.Builder
	for line := range strings.SplitSeq(text, "\n") {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		if lines.Len() > 0 {
			lines.WriteByte('\n')
		}
		lines.WriteString(line)
	}
	return lines.String()
}

// The fields before the text of an event in a Matroska block: the order, the
// layer, the style, the name, three margins, and the effect.
const subStationFields = 8

// The words of one Advanced SubStation event. An override block in braces is
// not words. A block that turns drawing on, with \p and a number above 0,
// makes the text after it the lines of a shape, until a block turns it off.
func subStationText(event string) string {
	fields := strings.SplitN(event, ",", subStationFields+1)
	if len(fields) <= subStationFields {
		return ""
	}
	var words strings.Builder
	drawing := false
	rest := fields[subStationFields]
	for rest != "" {
		text, after, opened := strings.Cut(rest, "{")
		if !drawing {
			words.WriteString(text)
		}
		if !opened {
			break
		}
		override, next, closed := strings.Cut(after, "}")
		if !closed {
			// A brace that nothing closes is text.
			if !drawing {
				words.WriteString("{" + after)
			}
			break
		}
		drawing = drawingAfter(override, drawing)
		rest = next
	}
	return substationSpaces.Replace(words.String())
}

// The line breaks and the hard space of SubStation text.
var substationSpaces = strings.NewReplacer(`\N`, "\n", `\n`, "\n", `\h`, " ")

// Whether drawing is on after an override block: \p0 turns it off and any
// other number turns it on. \pos and \pbo are other tags.
func drawingAfter(override string, drawing bool) bool {
	for tag := range strings.SplitSeq(override, `\`) {
		if scale, held := strings.CutPrefix(tag, "p"); held && scale != "" && scale[0] >= '0' && scale[0] <= '9' {
			drawing = strings.Trim(scale, "0 ") != ""
		}
	}
	return drawing
}

// The text of one 3GPP timed text sample: two bytes of length, and then the
// text. Boxes of style can follow it. A text with a byte order mark is
// UTF-16.
func timedText(sample []byte) string {
	if len(sample) < 2 {
		return ""
	}
	length := min(int(binary.BigEndian.Uint16(sample)), len(sample)-2)
	text := sample[2 : 2+length]
	if len(text) >= 2 {
		var order binary.ByteOrder
		switch {
		case text[0] == 0xFE && text[1] == 0xFF:
			order = binary.BigEndian
		case text[0] == 0xFF && text[1] == 0xFE:
			order = binary.LittleEndian
		}
		if order != nil {
			units := make([]uint16, 0, len(text)/2)
			for at := 2; at+1 < len(text); at += 2 {
				units = append(units, order.Uint16(text[at:]))
			}
			return string(utf16.Decode(units))
		}
	}
	return beforeZero(text)
}
