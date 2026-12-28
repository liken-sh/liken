// subtitlefonts writes copies of the fonts whose subtitles would draw too
// small. The build of the player image runs it.
//
//	subtitlefonts <house font> <fonts> <copies>
//
// libass scales a font until its box, usWinAscent plus usWinDescent in the
// OS/2 table, is as tall as the size of the text. A font of a script with
// tall marks or deep stacks declares a tall box, so its letters draw small
// beside those of Noto Sans: at 0.80 of the size in Hindi, and at 0.54 in
// Tibetan. libass has no option for this. So a copy declares the box of
// Noto Sans, the house font. Only those two numbers and the checksums
// differ from the file that Noto publishes.
package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
)

// stackRoom is how much deeper the box of a stacked script is than the one
// of the house font, in font sizes. The box is also the distance between
// two lines. In the house font's own box, the stacks of one line touch the
// marks of the next.
const stackRoom = 0.281

// stacked has the fonts of the scripts that put letters under each other.
var stacked = map[string]bool{
	"NotoSansBalinese-Regular.ttf":        true,
	"NotoSansGrantha-Regular.ttf":         true,
	"NotoSansJavanese-Regular.ttf":        true,
	"NotoSansKawi-Regular.ttf":            true,
	"NotoSansMarchen-Regular.ttf":         true,
	"NotoSansMyanmar-Regular.ttf":         true,
	"NotoSansSoyombo-Regular.ttf":         true,
	"NotoSansTaiTham-Regular.ttf":         true,
	"NotoSansZanabazarSquare-Regular.ttf": true,
	"NotoSerifDivesAkuru-Regular.ttf":     true,
	"NotoSerifTibetan-Regular.ttf":        true,
}

func main() {
	log.SetFlags(0)
	if len(os.Args) != 4 {
		log.Fatal("usage: subtitlefonts <house font> <fonts> <copies>")
	}
	if err := fit(os.Args[1], os.Args[2], os.Args[3]); err != nil {
		log.Fatal(err)
	}
}

// fit writes a copy of each font of src that has a taller box than the house
// font to dst.
func fit(house, src, dst string) error {
	data, err := os.ReadFile(house)
	if err != nil {
		return err
	}
	f, err := parse(data)
	if err != nil {
		return fmt.Errorf("%s: %w", house, err)
	}
	want := f.box()
	for name := range stacked {
		if _, err := os.Stat(filepath.Join(src, name)); err != nil {
			return fmt.Errorf("a font of a stacked script is missing: %w", err)
		}
	}
	paths, err := filepath.Glob(filepath.Join(src, "*.ttf"))
	if err != nil {
		return err
	}
	for _, path := range paths {
		name := filepath.Base(path)
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		f, err := parse(data)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		// A box that is 1% taller makes no difference on the screen.
		if f.box().height() <= want.height()*1.01 {
			continue
		}
		box := want
		if stacked[name] {
			box.descent += stackRoom
		}
		f.setBox(box)
		if err := os.WriteFile(filepath.Join(dst, name), f.data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// box is how far a font reaches over and under the baseline, in font sizes.
type box struct{ ascent, descent float64 }

func (b box) height() float64 { return b.ascent + b.descent }

// table is the place of a table in the file, and of its record in the
// directory at the start of the file.
type table struct{ record, offset, length int }

func (t table) in(data []byte) []byte { return data[t.offset : t.offset+t.length] }

// font is a TrueType file with one font.
type font struct {
	data   []byte
	tables map[string]table
}

// The offsets of the fields that this program reads or writes, from the
// OpenType specification.
const (
	headAdjustment = 8
	headUnits      = 18
	os2WinAscent   = 74
	os2WinDescent  = 76
)

func parse(data []byte) (*font, error) {
	if len(data) < 12 || binary.BigEndian.Uint32(data) != 0x00010000 {
		return nil, errors.New("the file is not a TrueType font")
	}
	f := &font{data: data, tables: map[string]table{}}
	for i := range int(binary.BigEndian.Uint16(data[4:])) {
		record := 12 + 16*i
		if len(data) < record+16 {
			return nil, errors.New("the file ends in its table directory")
		}
		t := table{
			record: record,
			offset: int(binary.BigEndian.Uint32(data[record+8:])),
			length: int(binary.BigEndian.Uint32(data[record+12:])),
		}
		if len(data) < t.offset+t.length {
			return nil, errors.New("the file ends in one of its tables")
		}
		f.tables[string(data[record:record+4])] = t
	}
	if f.tables["head"].length < headUnits+2 || f.tables["OS/2"].length < os2WinDescent+2 {
		return nil, errors.New("the font has no complete head and OS/2 tables")
	}
	return f, nil
}

func (f *font) units() float64 {
	return float64(binary.BigEndian.Uint16(f.tables["head"].in(f.data)[headUnits:]))
}

func (f *font) box() box {
	os2 := f.tables["OS/2"].in(f.data)
	return box{
		ascent:  float64(binary.BigEndian.Uint16(os2[os2WinAscent:])) / f.units(),
		descent: float64(binary.BigEndian.Uint16(os2[os2WinDescent:])) / f.units(),
	}
}

// setBox writes the box, and then the checksum of the table and the one of
// the file, which the head table has.
func (f *font) setBox(b box) {
	os2 := f.tables["OS/2"]
	fields := os2.in(f.data)
	binary.BigEndian.PutUint16(fields[os2WinAscent:], uint16(math.Round(b.ascent*f.units())))
	binary.BigEndian.PutUint16(fields[os2WinDescent:], uint16(math.Round(b.descent*f.units())))
	binary.BigEndian.PutUint32(f.data[os2.record+4:], checksum(fields))

	adjustment := f.tables["head"].in(f.data)[headAdjustment:]
	binary.BigEndian.PutUint32(adjustment, 0)
	binary.BigEndian.PutUint32(adjustment, 0xB1B0AFBA-checksum(f.data))
}

// checksum adds the big-endian words of data, with zeros after its end.
func checksum(data []byte) uint32 {
	var sum uint32
	for len(data) >= 4 {
		sum += binary.BigEndian.Uint32(data)
		data = data[4:]
	}
	var last [4]byte
	copy(last[:], data)
	return sum + binary.BigEndian.Uint32(last[:])
}
