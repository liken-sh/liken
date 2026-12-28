package main

// When a Person has no picture, the operator draws one: the person's
// initials in white on a colour chosen from the Person's name. The
// drawing goes in status.thumbnail like a picture from a source, so every screen
// shows the same image and no screen needs a fallback of its own.

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"hash/fnv"
	"image"
	"image/color"
	"image/draw"
	"math"
	"os"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	"golang.org/x/text/unicode/bidi"
	"golang.org/x/text/unicode/norm"
)

// palette holds the backdrop colours. Each one is dark enough that
// white text on it has a contrast ratio of at least 4.5 to 1, the WCAG
// AA level for text, so the initials stay readable on any of them.
var palette = []color.RGBA{
	{0xB7, 0x1C, 0x1C, 0xFF}, // red
	{0xAD, 0x14, 0x57, 0xFF}, // pink
	{0x6A, 0x1B, 0x9A, 0xFF}, // purple
	{0x45, 0x27, 0xA0, 0xFF}, // deep purple
	{0x28, 0x35, 0x93, 0xFF}, // indigo
	{0x15, 0x65, 0xC0, 0xFF}, // blue
	{0x00, 0x69, 0x5C, 0xFF}, // teal
	{0x2E, 0x7D, 0x32, 0xFF}, // green
	{0x55, 0x6B, 0x2F, 0xFF}, // olive
	{0xBF, 0x36, 0x0C, 0xFF}, // deep orange
	{0x5D, 0x40, 0x37, 0xFF}, // brown
	{0x37, 0x47, 0x4F, 0xFF}, // blue grey
}

// personColour returns the backdrop colour for one Person. It hashes
// metadata.name, which does not change, so the colour stays the same
// when the person edits their display name or nickname.
func personColour(name string) color.RGBA {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(name))
	return palette[hash.Sum32()%uint32(len(palette))]
}

// initials returns the letters to draw for a Person. A nickname gives
// the first letter of its first word. Without one, the display name
// gives the first letters of its first and last words. The CRD accepts
// a nickname of only spaces, which has no word, so such a nickname
// counts as none.
func initials(spec personSpec) string {
	words := strings.Fields(spec.DisplayName)
	if nickname := strings.Fields(spec.Nickname); len(nickname) > 0 {
		words = nickname[:1]
	}
	if len(words) == 0 {
		return ""
	}
	letters := firstLetter(words[0])
	if len(words) > 1 {
		letters += firstLetter(words[len(words)-1])
	}
	return letters
}

// firstLetter returns the first letter of a word as a capital. A letter
// and its accent can be two characters, and a Korean syllable can be
// three, so the word is composed first. The title case of a letter is
// its capital, except in a script such as Georgian, where a name does not
// start with one.
func firstLetter(word string) string {
	for _, letter := range norm.NFC.String(word) {
		if startsWord(letter) {
			return string(unicode.ToTitle(letter))
		}
	}
	return ""
}

// startsWord is false for the characters that can come before the first
// letter of a word: an invisible one such as a direction mark, a
// combining mark with no letter, and a vowel of Thai or Lao, which is
// written before the consonant that it follows in speech.
func startsWord(letter rune) bool {
	return unicode.IsGraphic(letter) && !unicode.IsMark(letter) &&
		!unicode.Is(unicode.Logical_Order_Exception, letter)
}

// Two letters use a smaller size than one. The letters of some scripts
// are wider, so initials whose ink has a longer diagonal than
// maxInkDiagonal are scaled down to it. That keeps the ink inside the
// circle that the person picker crops from the square, with a margin of
// 20 pixels.
const (
	oneLetterSize  = 128
	twoLetterSize  = 104
	maxInkDiagonal = thumbnailSide - 40
	initialsDPI    = 72
)

// initialsText is the letters to draw, from left to right, each with the
// font that has it.
type initialsText struct {
	letters []rune
	fonts   []*opentype.Font
}

func drawInitials(p *person, fonts fontDirectory) string {
	out := image.NewRGBA(image.Rect(0, 0, thumbnailSide, thumbnailSide))
	draw.Draw(out, out.Bounds(), image.NewUniform(personColour(p.Metadata.Name)), image.Point{}, draw.Src)

	var text initialsText
	for _, letter := range leftToRight(initials(p.Spec)) {
		found, err := fonts.find(letter)
		if err != nil {
			// A letter that no font has would draw as an empty box, so
			// the drawing leaves it out.
			fmt.Fprintf(os.Stderr, "people-operator: drawing the initials of the Person %s: %v\n", p.Metadata.Name, err)
			continue
		}
		defer found.close()
		text.letters = append(text.letters, letter)
		text.fonts = append(text.fonts, found.font)
	}
	text.drawCentred(out)
	return thumbnailURI(markInitials(encodeJPEG(out)))
}

// leftToRight returns the initials in the order that they draw in. The
// first letter gives the direction, so an Arabic or Hebrew name has its
// first initial on the right.
func leftToRight(initials string) []rune {
	letters := []rune(initials)
	if len(letters) > 0 {
		properties, _ := bidi.LookupRune(letters[0])
		if class := properties.Class(); class == bidi.R || class == bidi.AL {
			slices.Reverse(letters)
		}
	}
	return letters
}

// drawCentred draws the text in white, with the centre of its ink at the
// centre of the image. It measures the ink, because the letters of each
// script have their own height and position on the line.
func (t initialsText) drawCentred(out draw.Image) {
	size := float64(oneLetterSize)
	if len(t.letters) > 1 {
		size = twoLetterSize
	}
	ink := t.ink(size)
	if diagonal := math.Hypot(float64(ink.Max.X-ink.Min.X), float64(ink.Max.Y-ink.Min.Y)) / 64; diagonal > maxInkDiagonal {
		size *= maxInkDiagonal / diagonal
		ink = t.ink(size)
	}

	writer := &font.Drawer{Dst: out, Src: image.White, Dot: fixed.Point26_6{
		X: (fixed.I(thumbnailSide) - ink.Min.X - ink.Max.X) / 2,
		Y: (fixed.I(thumbnailSide) - ink.Min.Y - ink.Max.Y) / 2,
	}}
	for index, letter := range t.letters {
		writer.Face = initialsFace(t.fonts[index], size)
		writer.DrawString(string(letter))
	}
}

// ink returns the bounds of the letters when the text starts at the
// origin.
func (t initialsText) ink(size float64) fixed.Rectangle26_6 {
	var ink fixed.Rectangle26_6
	var dot fixed.Point26_6
	for index, letter := range t.letters {
		bounds, advance, _ := initialsFace(t.fonts[index], size).GlyphBounds(letter)
		ink = ink.Union(bounds.Add(dot))
		dot.X += advance
	}
	return ink
}

func initialsFace(source *opentype.Font, size float64) font.Face {
	// NewFace fails only for options it cannot use, and these are valid.
	face, _ := opentype.NewFace(source, &opentype.FaceOptions{Size: size, DPI: initialsDPI, Hinting: font.HintingFull})
	return face
}

// initialsMark is a JPEG comment segment (COM, 0xFFFE) that goes right
// after the start-of-image marker of every initials drawing. After a
// failed read, the operator keeps a real picture but redraws initials.
// The status has no field that says which one it holds, so the
// operator marks its own drawings. JPEG decoders skip comment segments.
//
// The number is the version of the drawing. After a change that the
// drawings of an earlier release need, raise it and add the mark of that
// release to earlierInitialsMarks. The operator then draws each of them
// again, once.
var initialsMark = commentSegment("people-operator initials 2")

// firstInitialsMark is the mark of the first drawings, which had only the
// Latin, Greek, and Cyrillic scripts. Any other letter was an empty box.
var firstInitialsMark = commentSegment("people-operator initials")

var earlierInitialsMarks = [][]byte{firstInitialsMark}

// commentSegment returns the start-of-image marker and a comment. The
// length in a segment counts its own two bytes.
func commentSegment(text string) []byte {
	length := len(text) + 2
	return append([]byte{0xFF, 0xD8, 0xFF, 0xFE, byte(length >> 8), byte(length)}, text...)
}

// markInitials replaces the start-of-image marker, the first two bytes
// of a JPEG, with initialsMark, which begins with the same marker.
func markInitials(encoded []byte) []byte {
	return append(slices.Clone(initialsMark), encoded[2:]...)
}

func isInitials(thumbnail string) bool {
	return hasMark(thumbnail, initialsMark) || isEarlierInitials(thumbnail)
}

// isEarlierInitials reports whether a thumbnail is initials that an
// earlier release drew.
func isEarlierInitials(thumbnail string) bool {
	return slices.ContainsFunc(earlierInitialsMarks, func(mark []byte) bool { return hasMark(thumbnail, mark) })
}

// hasMark decodes only the base64 characters that cover the mark. Each
// four characters are three bytes, so the last of them can hold bytes
// that follow the mark. A mark is not the start of a longer one, because
// the length of the text comes before the text.
func hasMark(thumbnail string, mark []byte) bool {
	payload, found := strings.CutPrefix(thumbnail, thumbnailPrefix)
	head := base64.StdEncoding.EncodedLen(len(mark))
	if !found || len(payload) < head {
		return false
	}
	decoded, err := base64.StdEncoding.DecodeString(payload[:head])
	return err == nil && bytes.HasPrefix(decoded, mark)
}
