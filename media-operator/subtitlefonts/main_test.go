package main

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

const notoSans = "../../brand/fonts/NotoSans-Regular.ttf"

// tall writes a copy of Noto Sans with a taller box to dir.
func tall(t *testing.T, dir, name string, em box) {
	t.Helper()
	data, err := os.ReadFile(notoSans)
	if err != nil {
		t.Fatal(err)
	}
	f, err := parse(data)
	if err != nil {
		t.Fatal(err)
	}
	f.setBox(em)
	if err := os.WriteFile(filepath.Join(dir, name), f.data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func readBox(t *testing.T, path string) box {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := parse(data)
	if err != nil {
		t.Fatal(err)
	}
	return f.box()
}

func TestATallFontGetsTheBoxOfTheHouseFont(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	house := readBox(t, notoSans)
	tall(t, src, "NotoSansDevanagari-Regular.ttf", box{1.4, 0.51})
	for name := range stacked {
		tall(t, src, name, box{1.6, 1.2})
	}
	if err := fit(notoSans, src, dst); err != nil {
		t.Fatal(err)
	}
	if got := readBox(t, filepath.Join(dst, "NotoSansDevanagari-Regular.ttf")); got != house {
		t.Errorf("the box is %v, want %v", got, house)
	}
	want := box{house.ascent, house.descent + stackRoom}
	for name := range stacked {
		if got := readBox(t, filepath.Join(dst, name)); got != want {
			t.Errorf("the box of %s is %v, want %v", name, got, want)
		}
	}
}

func TestAFontThatIsNotTallHasNoCopy(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	tall(t, src, "NotoSansThai-Regular.ttf", box{1.0, 0.45})
	for name := range stacked {
		tall(t, src, name, box{1.6, 1.2})
	}
	collection := []byte("ttcf\x00\x02\x00\x00")
	if err := os.WriteFile(filepath.Join(src, "NotoSansCJK-Regular.ttc"), collection, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := fit(notoSans, src, dst); err != nil {
		t.Fatal(err)
	}
	copies, err := os.ReadDir(dst)
	if err != nil {
		t.Fatal(err)
	}
	if len(copies) != len(stacked) {
		t.Errorf("%d fonts have a copy, want only the %d stacked ones", len(copies), len(stacked))
	}
}

// Noto can rename a file. The build has to stop, or the script would draw
// small again.
func TestAMissingStackedFontIsAnError(t *testing.T) {
	if err := fit(notoSans, t.TempDir(), t.TempDir()); err == nil {
		t.Error("a directory with none of the stacked fonts gave no error")
	}
}

func TestTheChecksumsOfACopyAreRight(t *testing.T) {
	dir := t.TempDir()
	tall(t, dir, "font.ttf", box{1.4, 0.51})
	data, err := os.ReadFile(filepath.Join(dir, "font.ttf"))
	if err != nil {
		t.Fatal(err)
	}
	if got := checksum(data); got != 0xB1B0AFBA {
		t.Errorf("the checksum of the file is %#x, want 0xB1B0AFBA", got)
	}
	f, err := parse(data)
	if err != nil {
		t.Fatal(err)
	}
	os2 := f.tables["OS/2"]
	if got, want := binary.BigEndian.Uint32(data[os2.record+4:]), checksum(os2.in(data)); got != want {
		t.Errorf("the checksum of OS/2 is %#x, want %#x", got, want)
	}
}

func TestAFileThatIsNotAFontIsAnError(t *testing.T) {
	good, err := os.ReadFile(notoSans)
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"empty":     nil,
		"cut off":   good[:40],
		"no tables": append([]byte{0, 1, 0, 0}, make([]byte, 8)...),
		"text":      []byte("this is not a font file"),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parse(data); err == nil {
				t.Error("parse gave no error")
			}
		})
	}
}
