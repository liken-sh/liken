package main

import (
	"encoding/base64"
	"image"
	"math"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/image/font/sfnt"
)

func TestInitials(t *testing.T) {
	cases := []struct {
		name string
		spec personSpec
		want string
	}{
		{"one word", personSpec{DisplayName: "Ada"}, "A"},
		{"the first and the last word", personSpec{DisplayName: "Ada King Lovelace"}, "AL"},
		{"the nickname over the display name", personSpec{DisplayName: "Ada Lovelace", Nickname: "countess"}, "C"},
		{"a letter outside ASCII", personSpec{DisplayName: "élodie"}, "É"},
		{"a letter and its accent as two characters", personSpec{DisplayName: "e\u0301lodie"}, "É"},
		{"a Korean syllable as its parts", personSpec{DisplayName: "\u1100\u1175\u11b7"}, "김"},
		{"an invisible direction mark before the name", personSpec{DisplayName: "\u200fليلى"}, "ل"},
		{"an accent on nothing", personSpec{DisplayName: "\u0301"}, ""},
		{"a script whose names have no capitals", personSpec{DisplayName: "ნინო"}, "ნ"},
		{"a Thai vowel that is written before its consonant", personSpec{DisplayName: "เอก"}, "อ"},
		{"no name", personSpec{DisplayName: "  "}, ""},
		{"a nickname of only spaces", personSpec{DisplayName: "Ada Lovelace", Nickname: " "}, "AL"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := initials(c.spec); got != c.want {
				t.Errorf("initials = %q, want %q", got, c.want)
			}
		})
	}
}

// A Person's colour depends only on its name, so it is the same on every
// pass and after a change of display name.
func TestAPersonKeepsOneColour(t *testing.T) {
	first, second := personColour("ada"), personColour("ada")
	if first != second || !slices.Contains(palette, first) {
		t.Errorf("personColour(ada) = %v, then %v, want one colour of the palette", first, second)
	}
}

// The initials drawing is filled with the Person's colour and carries
// the mark that tells it from a picture from a source.
func TestTheInitialsAreMarked(t *testing.T) {
	p := ada("")
	thumbnail := drawInitials(&p, testFonts)

	if !isInitials(thumbnail) {
		t.Error("isInitials is false for the drawn initials, want true")
	}
	r, g, b, _ := decodeThumbnail(t, thumbnail).At(2, 2).RGBA()
	if got := colourOf(r, g, b); !near(got, personColour("ada")) {
		t.Errorf("the corner is %v, want the Person's colour %v", got, personColour("ada"))
	}
}

// A picture from a source is never detected as initials.
func TestAPictureIsNotInitials(t *testing.T) {
	photo, err := makeThumbnail(solid(t, 8, 8, green), blue)
	if err != nil {
		t.Fatalf("making the thumbnail of a picture: %v", err)
	}
	for _, thumbnail := range []string{photo, "", "data:image/jpeg;base64,/9j/"} {
		if isInitials(thumbnail) {
			t.Errorf("isInitials(%.40q) is true, want false", thumbnail)
		}
	}
}

// testFonts has the layout of the fonts image, with a few letters in each
// file. testdata/fonts/README.md lists them.
const testFonts fontDirectory = "testdata/fonts"

// The brand's font draws each letter that it has. Any other letter comes
// from the font of its script, then from Noto Sans CJK in its Japanese
// form, then from the other Noto fonts, and last from Unifont.
func TestTheFontOfALetter(t *testing.T) {
	cases := []struct {
		name   string
		letter rune
		want   string
	}{
		{"Latin", 'A', "Noto Sans SemiBold"},
		{"Cyrillic", 'Ж', "Noto Sans SemiBold"},
		{"Han, which Unifont has too", '骨', "Noto Sans CJK JP"},
		{"Korean", '김', "Noto Sans CJK JP"},
		{"Arabic, which Unifont has too", 'م', "Noto Sans Arabic Regular"},
		{"Arabic, which a font for subtitles has too", 'ل', "Noto Sans Arabic Regular"},
		{"Tamil, which an earlier font has too", 'ப', "Noto Sans Tamil Regular"},
		{"a letter that only the last resort has", 'ⴰ', "Unifont"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			found, err := testFonts.find(c.letter)
			if err != nil {
				t.Fatalf("finding a font for %c: %v", c.letter, err)
			}
			defer found.close()
			if name, err := found.font.Name(nil, sfnt.NameIDFull); err != nil || name != c.want {
				t.Errorf("the font of %c is %q, %v, want %q", c.letter, name, err, c.want)
			}
		})
	}
}

// Each script draws a letter, not the empty box that a font draws for a
// letter it does not have. The ink is in the centre of the square and
// inside the circle that the person picker crops from it, with a margin.
func TestTheInitialsOfEachScriptAreCentredLetters(t *testing.T) {
	cases := []struct{ name, displayName string }{
		{"one Latin letter", "Ada"},
		{"a letter with an accent", "Élodie"},
		{"a letter with a descender", "Quill"},
		{"the widest Latin letters", "Wanda Mills"},
		{"Cyrillic", "Жанна"},
		{"two letters that are too wide for the margin", "Жанна Щукина"},
		{"two letters that are wider than the square", "Ԫ Ԫ"},
		{"Japanese", "佐藤 骨"},
		{"Korean", "김 수"},
		{"Arabic", "ليلى منصور"},
		{"only the last resort", "ⴰ"},
		{"two fonts", "Ada 佐藤"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ink := inkOf(t, drawing(c.displayName, testFonts))

			if ink.Empty() {
				t.Fatal("the drawing has no ink, want the initials")
			}
			if x, y := ink.Min.X+ink.Max.X, ink.Min.Y+ink.Max.Y; math.Abs(float64(x-thumbnailSide)) > 4 || math.Abs(float64(y-thumbnailSide)) > 4 {
				t.Errorf("the ink is %v, want it centred in the %d pixel square", ink, thumbnailSide)
			}
			if diagonal := math.Hypot(float64(ink.Dx()), float64(ink.Dy())); diagonal > maxInkDiagonal+2 {
				t.Errorf("the ink is %v with a diagonal of %.0f, want at most %d, and 2 for the edges of the letters", ink, diagonal, maxInkDiagonal)
			}
		})
	}
}

// drawing returns the initials of a Person with one display name. Every
// drawing has the colour of the same Person.
func drawing(displayName string, fonts fontDirectory) string {
	p := ada("")
	p.Spec.DisplayName = displayName
	return drawInitials(&p, fonts)
}

// inkOf returns the bounds of the white pixels of a thumbnail.
func inkOf(t *testing.T, thumbnail string) image.Rectangle {
	t.Helper()
	img := decodeThumbnail(t, thumbnail)
	return inkIn(img, img.Bounds())
}

func inkIn(img image.Image, area image.Rectangle) image.Rectangle {
	var ink image.Rectangle
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			if r, g, b, _ := img.At(x, y).RGBA(); min(r, g, b) > 0xC000 {
				ink = ink.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return ink
}

// Two letters of one script draw differently from each other. As empty
// boxes they were equal.
func TestTwoLettersDoNotDrawTheSameBox(t *testing.T) {
	cases := []struct{ name, one, other string }{
		{"Japanese", "佐", "藤"},
		{"Korean", "김", "수"},
		{"Arabic", "ل", "م"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if drawing(c.one, testFonts) == drawing(c.other, testFonts) {
				t.Errorf("%s and %s draw the same picture, want two letters", c.one, c.other)
			}
		})
	}
}

// Arabic runs from right to left, so the first initial is on the right.
// ل is taller than م.
func TestArabicInitialsRunFromRightToLeft(t *testing.T) {
	img := decodeThumbnail(t, drawing("ليلى منصور", testFonts))
	left := inkIn(img, image.Rect(0, 0, thumbnailSide/2, thumbnailSide))
	right := inkIn(img, image.Rect(thumbnailSide/2, 0, thumbnailSide, thumbnailSide))

	if right.Min.Y >= left.Min.Y {
		t.Errorf("the ink on the right is %v and on the left %v, want the taller ل on the right", right, left)
	}
}

// A letter that no font has leaves only the background and the letters
// that a font has. The same holds with no fonts directory, and for an
// emoji that only the color emoji font has, which cannot be drawn.
func TestALetterWithNoFontIsLeftOut(t *testing.T) {
	cases := []struct {
		name, displayName string
		fonts             fontDirectory
		sameAs            string
	}{
		{"no font has the letter", "Ada 東", testFonts, "Ada"},
		{"only the color emoji font has it", "Ada 😀", testFonts, "Ada"},
		{"no fonts directory", "Ada 佐藤", "testdata/no-fonts", "Ada"},
		{"no fonts directory and no Latin letter", "佐藤", "testdata/no-fonts", ""},
		{"a file that is not a font", "佐藤", "testdata/not-fonts", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := drawing(c.displayName, c.fonts)
			if got != drawing(c.sameAs, c.fonts) {
				t.Errorf("the drawing of %q differs from the drawing of %q, want the same", c.displayName, c.sameAs)
			}
			if !isInitials(got) {
				t.Error("isInitials is false for the drawing, want true")
			}
		})
	}
}

// The operator runs for months, so a font file that stays open after a
// drawing would use up its file descriptors. The garbage collector closes
// a file that nothing holds, which can hide the mistake, so it is off for
// this test.
func TestADrawingLeavesNoFontOpen(t *testing.T) {
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	cases := []struct {
		name, displayName string
		fonts             fontDirectory
	}{
		{"the fonts that draw the letters", "佐藤 منصور", testFonts},
		{"the fonts that do not have the letter", "東", testFonts},
		{"a file that is not a font", "佐藤", "testdata/not-fonts"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			drawing(c.displayName, c.fonts)

			if open := openFiles(t, string(c.fonts)); len(open) > 0 {
				t.Errorf("the drawing left %q open, want no open font", open)
			}
		})
	}
}

// openFiles returns the files under a directory that this process has
// open. /proc lists them on Linux, where CI and the operator run.
func openFiles(t *testing.T, directory string) []string {
	t.Helper()
	root, err := filepath.Abs(directory)
	if err != nil {
		t.Fatalf("finding the path of %s: %v", directory, err)
	}
	descriptors, err := filepath.Glob("/proc/self/fd/*")
	if err != nil || len(descriptors) == 0 {
		t.Fatalf("listing /proc/self/fd: %d entries, %v, want the open files", len(descriptors), err)
	}
	var open []string
	for _, descriptor := range descriptors {
		// The descriptor of the listing itself is closed by now, so its
		// link has no target.
		if target, err := os.Readlink(descriptor); err == nil && strings.HasPrefix(target, root+"/") {
			open = append(open, target)
		}
	}
	return open
}

// asFirstDrawn replaces the mark of a drawing with the mark of the first
// releases, whose drawings had boxes for most scripts.
func asFirstDrawn(t *testing.T, thumbnail string) string {
	t.Helper()
	encoded, err := base64.StdEncoding.DecodeString(thumbnail[len(thumbnailPrefix):])
	if err != nil {
		t.Fatalf("decoding the thumbnail: %v", err)
	}
	return thumbnailURI(append(slices.Clone(firstInitialsMark), encoded[len(initialsMark):]...))
}

// After an upgrade, the operator draws the initials of an earlier release
// again, once, and writes nothing after that.
func TestInitialsOfAnEarlierReleaseAreDrawnAgainOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := startFakeAPI(t)
		old := ada("")
		current := drawInitials(&old, testFonts)
		old.Status.Thumbnail = asFirstDrawn(t, current)
		old.Status.Conditions = []condition{{
			Type: avatarReady, Status: "True", Reason: reasonInitials, ObservedGeneration: 1,
			LastTransitionTime: time.Now().UTC().Truncate(time.Second),
		}}
		api.putPersonWithStatus(old)
		if !isInitials(old.Status.Thumbnail) {
			t.Fatal("isInitials is false for the drawing of an earlier release, want true")
		}

		w := startWorldOn(t, api)
		if got := w.api.person(t, "ada").Status.Thumbnail; got != current {
			t.Errorf("the thumbnail is %.80q, want the initials drawn again", got)
		}
		time.Sleep(recheckInterval)
		w.waitForIdle()
		if got := w.api.statusWrites(); got != 1 {
			t.Errorf("the operator wrote the status %d times, want once", got)
		}
	})
}
