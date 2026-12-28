package main

// The font that draws a letter of a person's initials. Noto Sans, the
// brand's font, is in the binary and has the Latin, Greek, and Cyrillic
// scripts. The fonts of every other script are files in the operator's
// image, from the fonts component. They are about 60 MB, so the operator
// opens one only for a letter that the brand's font does not have, reads
// only the parts that it needs, and closes it after the drawing.
//
// The order of the fonts is the one that the screens use, in
// brand/iced/src/font.rs, so a name and its initials draw in one style.

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/image/font/opentype"

	"github.com/liken-sh/liken/brand/fonts"
)

var brandFont = mustParseFont(fonts.SemiBold)

func mustParseFont(ttf []byte) *opentype.Font {
	parsed, err := opentype.Parse(ttf)
	if err != nil {
		panic(err)
	}
	return parsed
}

// fontDirectory is a directory with the layout of the fonts image: the
// font files are in subdirectories, one for each project.
type fontDirectory string

const imageFonts fontDirectory = "/usr/share/fonts"

// foundFont is a font that has a letter. The font reads its file while it
// draws, so the caller calls close after the drawing.
type foundFont struct {
	font  *opentype.Font
	close func()
}

// find returns the first font that has the letter. The error says why
// there is none.
func (d fontDirectory) find(letter rune) (foundFont, error) {
	if has(brandFont, letter) {
		return foundFont{font: brandFont, close: func() {}}, nil
	}
	missing := fmt.Errorf("no font in %s has the letter %q (%U)", d, letter, letter)
	for _, path := range d.filesFor(letter) {
		found, err := openFont(path)
		if err != nil {
			missing = fmt.Errorf("%w, and %w", missing, err)
			continue
		}
		if has(found.font, letter) {
			return found, nil
		}
		found.close()
	}
	return foundFont{}, missing
}

// has reports whether the font has a glyph of its own for the letter.
// Glyph 0 is the empty box.
func has(font *opentype.Font, letter rune) bool {
	glyph, err := font.GlyphIndex(nil, letter)
	return err == nil && glyph != 0
}

// openFont opens a font file, or the first font of a collection. The
// first font of Noto Sans CJK has the Japanese form of each Han
// character, which is the form that the screens draw.
func openFont(path string) (foundFont, error) {
	file, err := os.Open(path)
	if err != nil {
		return foundFont{}, err
	}
	closeFile := func() { _ = file.Close() }
	collection, err := opentype.ParseCollectionReaderAt(file)
	if err == nil {
		var first *opentype.Font
		if first, err = collection.Font(0); err == nil {
			return foundFont{font: first, close: closeFile}, nil
		}
	}
	closeFile()
	return foundFont{}, fmt.Errorf("parsing the font %s: %w", path, err)
}

// filesFor returns the font files to try for a letter, in order:
//
//  1. the Noto font of the letter's script
//  2. Noto Sans CJK
//  3. the other Noto fonts, by name
//  4. GNU Unifont, a bitmap font that has nearly every script
//
// The font of the script comes first because some fonts also have a few
// letters of another script. Noto Sans Grantha has two Tamil letters.
//
// Noto Color Emoji is not in the list, because its glyphs are color
// bitmaps and the opentype package draws only outlines. An emoji draws
// from another font that has an outline of it.
func (d fontDirectory) filesFor(letter rune) []string {
	// Glob fails only for a malformed pattern. A missing directory has no
	// files.
	files, _ := filepath.Glob(filepath.Join(string(d), "*", "*.[ot]t[fc]"))
	files = slices.DeleteFunc(files, func(path string) bool {
		return strings.HasPrefix(filepath.Base(path), "NotoColorEmoji")
	})
	script := scriptOf(letter)
	rank := func(path string) int {
		name := filepath.Base(path)
		switch {
		case script != "" && isFontOf(name, script):
			return 0
		case strings.HasPrefix(name, "NotoSansCJK"):
			return 1
		case strings.HasPrefix(name, "Noto"):
			return 2
		}
		return 3
	}
	// Glob sorts by name, and the stable sort keeps that order in a rank.
	slices.SortStableFunc(files, func(a, b string) int { return rank(a) - rank(b) })
	return files
}

// scriptOf returns the Unicode name of the letter's script, such as
// "Arabic" or "Old_Turkic".
func scriptOf(letter rune) string {
	for name, table := range unicode.Scripts {
		if unicode.Is(table, letter) {
			return name
		}
	}
	return ""
}

// isFontOf reports whether a file is the Noto font of a script, as
// NotoSansOldTurkic-Regular.ttf is of Old_Turkic. The two names differ in
// case for some scripts, such as NKo and Nko.
func isFontOf(file, script string) bool {
	family, _, _ := strings.Cut(file, "-")
	script = strings.ReplaceAll(script, "_", "")
	return strings.EqualFold(family, "NotoSans"+script) || strings.EqualFold(family, "NotoSerif"+script)
}
