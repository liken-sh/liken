package main

// What these tests prove: the answers in programs/testdata/color are those of
// this program for the sheets beside them. The sheets are test pictures that
// ffmpeg and Pillow drew, in each form of JPEG that a program writes for
// tiles, and some broken ones. RECORD=1 writes the answers.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"os"
	"path/filepath"
	"testing"
)

// samplesOf is the hash of every sample that the decoder read: each component
// in turn, for every pixel from left to right and from the top down.
func samplesOf(sheet image.Image) (colors, hash string) {
	var planes []func(x, y int) byte
	switch sheet := sheet.(type) {
	case *image.Gray:
		colors = "Gray"
		planes = append(planes, func(x, y int) byte { return sheet.GrayAt(x, y).Y })
	case *image.YCbCr:
		colors = "YCbCr"
		planes = append(planes, func(x, y int) byte { return sheet.Y[sheet.YOffset(x, y)] },
			func(x, y int) byte { return sheet.Cb[sheet.COffset(x, y)] },
			func(x, y int) byte { return sheet.Cr[sheet.COffset(x, y)] })
	case *image.RGBA:
		colors = "Rgb"
		planes = append(planes, func(x, y int) byte { return sheet.RGBAAt(x, y).R },
			func(x, y int) byte { return sheet.RGBAAt(x, y).G }, func(x, y int) byte { return sheet.RGBAAt(x, y).B })
	}
	var samples []byte
	for _, plane := range planes {
		for y := range sheet.Bounds().Dy() {
			for x := range sheet.Bounds().Dx() {
				samples = append(samples, plane(x, y))
			}
		}
	}
	sum := sha256.Sum256(samples)
	return colors, hex.EncodeToString(sum[:])
}

func TestTheRecordedColorsAreCurrent(t *testing.T) {
	type sheetAnswer struct {
		Name    string `json:"name"`
		Width   int    `json:"width"`
		Height  int    `json:"height"`
		Colors  string `json:"colors"`
		Samples string `json:"samples"`
		Error   string `json:"error"`
	}
	type answer struct {
		Tiles     string        `json:"tiles"`
		Sheets    []sheetAnswer `json:"sheets"`
		Pictures  int           `json:"pictures"`
		Colorless int           `json:"colorless"`
		Error     string        `json:"error"`
	}
	recorded := filepath.Join("programs", "testdata", "color")
	entries, err := os.ReadDir(recorded)
	if err != nil {
		t.Fatal(err)
	}
	var answers []answer
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		made := answer{Tiles: entry.Name()}
		directory := filepath.Join(recorded, entry.Name())
		measured, err := measureColors(t.Context(), directory)
		made.Pictures, made.Colorless = measured.pictures, measured.colorless
		if err != nil {
			made.Error = err.Error()
		}
		layout, err := narrowestLayout(directory)
		if err != nil {
			t.Fatal(err)
		}
		sheets, err := sheetsIn(layout.folder)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range sheets {
			read := sheetAnswer{Name: name}
			sheet, err := decodeSheet(filepath.Join(layout.folder, name))
			if err != nil {
				read.Error = err.Error()
			} else {
				read.Width, read.Height = sheet.Bounds().Dx(), sheet.Bounds().Dy()
				read.Colors, read.Samples = samplesOf(sheet)
			}
			made.Sheets = append(made.Sheets, read)
		}
		answers = append(answers, made)
	}
	keepRecorded(t, "color.json", answers)
}

// A sheet with one byte changed, and what the decoder says of it. The list has
// one change for each fault that the decoder names. RECORD=1 writes only the
// faults, so a new entry needs its sheet, its place, and its byte.
func TestTheRecordedFaultsAreCurrent(t *testing.T) {
	type fault struct {
		Sheet string `json:"sheet"`
		At    int    `json:"at"`
		Byte  byte   `json:"byte"`
		Error string `json:"error"`
	}
	recorded := filepath.Join("programs", "testdata", "color")
	held, err := os.ReadFile(recorded + "-faults.json")
	if err != nil {
		t.Fatal(err)
	}
	var faults []fault
	if err := json.Unmarshal(held, &faults); err != nil {
		t.Fatal(err)
	}
	changed := filepath.Join(t.TempDir(), "0.jpg")
	for i, entry := range faults {
		sheet, err := os.ReadFile(filepath.Join(recorded, filepath.FromSlash(entry.Sheet)))
		if err != nil {
			t.Fatal(err)
		}
		sheet[entry.At] = entry.Byte
		if err := os.WriteFile(changed, sheet, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := decodeSheet(changed); err != nil {
			faults[i].Error = err.Error()
		}
	}
	keepRecorded(t, "color-faults.json", faults)
}
