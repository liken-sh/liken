package main

// What these tests read: whether the pictures of a video have color, from
// sheets that the tests draw. No frame of a film is in the repository.

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The thumbnails of a drawn sheet, smaller than a real one so that a test
// draws a whole film in milliseconds.
const (
	drawnWidth  = 160
	drawnHeight = 90
	drawnGrid   = 5
	drawnSheet  = drawnGrid * drawnGrid
)

var drawnLayout = fmt.Sprintf("%d - %dx%d", drawnWidth, drawnGrid, drawnGrid)

// One pixel's color from its place in the picture, from 0 to 1, and the number
// of the picture in the film.
type filmScene func(picture int, x, y float64) color.RGBA

// A scene in full color that changes with each picture: a sky over a ground,
// with a figure in a coat of a third color.
func colorScene(picture int, x, y float64) color.RGBA {
	shift := float64(picture%7) / 7
	switch {
	case x > 0.3+shift/3 && x < 0.5+shift/3 && y > 0.3 && y < 0.9:
		return color.RGBA{R: 190, G: uint8(40 + 60*shift), B: 50, A: 255}
	case y < 0.5:
		return color.RGBA{R: uint8(90 + 80*y), G: uint8(140 + 60*x), B: 220, A: 255}
	default:
		return color.RGBA{R: uint8(120 * y), G: uint8(130*y + 20*x), B: uint8(60 * y), A: 255}
	}
}

func grayOf(c color.RGBA) float64 {
	return 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
}

func grayScene(picture int, x, y float64) color.RGBA {
	gray := uint8(grayOf(colorScene(picture, x, y)))
	return color.RGBA{R: gray, G: gray, B: gray, A: 255}
}

// One tint over the gray scene, as the share of each of the three components.
func tinted(r, g, b float64) filmScene {
	return func(picture int, x, y float64) color.RGBA {
		gray := grayOf(grayScene(picture, x, y))
		level := func(share float64) uint8 { return uint8(min(gray*share, 255)) }
		return color.RGBA{R: level(r), G: level(g), B: level(b), A: 255}
	}
}

var (
	sepiaPrint = tinted(1.35, 1.2, 0.94)
	nightTint  = tinted(0.5, 0.75, 1.3)
)

// The color scene with only this share of its color left.
func drained(share float64) filmScene {
	return func(picture int, x, y float64) color.RGBA {
		c := colorScene(picture, x, y)
		gray := grayOf(c)
		level := func(value uint8) uint8 { return uint8(gray + share*(float64(value)-gray)) }
		return color.RGBA{R: level(c.R), G: level(c.G), B: level(c.B), A: 255}
	}
}

// The first film for its share of every ten pictures, and the second for the
// rest.
func partly(ofTen int, first, second filmScene) filmScene {
	return func(picture int, x, y float64) color.RGBA {
		if picture%10 < ofTen {
			return first(picture, x, y)
		}
		return second(picture, x, y)
	}
}

// A gray scene with one thing in red.
func redCoat(picture int, x, y float64) color.RGBA {
	if x > 0.4 && x < 0.6 && y > 0.3 && y < 0.8 {
		return color.RGBA{R: 200, G: 30, B: 30, A: 255}
	}
	return grayScene(picture, x, y)
}

// The gray scene between the black bars of a wide film.
func behindBars(film filmScene) filmScene {
	return func(picture int, x, y float64) color.RGBA {
		if y < 0.12 || y > 0.88 {
			return color.RGBA{A: 255}
		}
		return film(picture, x, y)
	}
}

// Writes the tile directory of a film with this many pictures. The rest of the
// last sheet is black, as ffmpeg leaves it.
func drawTiles(t *testing.T, directory string, pictures int, film filmScene) {
	t.Helper()
	folder := filepath.Join(directory, drawnLayout)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	for sheet := 0; sheet*drawnSheet < pictures; sheet++ {
		drawn := image.NewRGBA(image.Rect(0, 0, drawnGrid*drawnWidth, drawnGrid*drawnHeight))
		for py := range drawnGrid * drawnHeight {
			for px := range drawnGrid * drawnWidth {
				picture := sheet*drawnSheet + py/drawnHeight*drawnGrid + px/drawnWidth
				pixel := color.RGBA{A: 255}
				if picture < pictures {
					pixel = film(picture, float64(px%drawnWidth)/drawnWidth, float64(py%drawnHeight)/drawnHeight)
				}
				drawn.SetRGBA(px, py, pixel)
			}
		}
		writeSheet(t, filepath.Join(folder, fmt.Sprintf("%d.jpg", sheet)), drawn)
	}
}

func writeSheet(t *testing.T, path string, sheet image.Image) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := jpeg.Encode(file, sheet, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
}

func TestThePicturesOfAFilmHaveColorOrNot(t *testing.T) {
	cases := []struct {
		name string
		film filmScene
		want bool
	}{
		{"gray", grayScene, true},
		{"gray behind black bars", behindBars(grayScene), true},
		{"a sepia print", sepiaPrint, true},
		{"a night tint", nightTint, true},
		{"a tint for each scene", partly(5, sepiaPrint, nightTint), true},
		{"a tenth in color", partly(1, colorScene, grayScene), true},
		{"a third in color", partly(3, colorScene, grayScene), false},
		{"a sepia frame around a story in color", partly(3, sepiaPrint, colorScene), false},
		{"a red coat in every scene", redCoat, false},
		{"a red coat in a tenth of them", partly(1, redCoat, grayScene), true},
		{"drained color", drained(0.25), false},
		{"color", colorScene, false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			directory := t.TempDir()
			drawTiles(t, directory, 50, test.film)

			measured, err := measureColors(t.Context(), directory)

			if err != nil {
				t.Fatal(err)
			}
			_, member := blackAndWhite(themeSubject{pictures: []pictureEvidence{{pictures: measured.pictures,
				colorless: measured.colorless}}, seconds: featureSeconds})
			if member != test.want {
				t.Errorf("%d of %d pictures have no color, so black and white = %v, want %v",
					measured.colorless, measured.pictures, member, test.want)
			}
		})
	}
}

// The end of the last sheet is black, and so is a fade. Counted as pictures
// with no color, they would make a short color film a black and white one.
func TestABlackPictureCountsForNothing(t *testing.T) {
	directory := t.TempDir()
	drawTiles(t, directory, 130, partly(2, func(int, float64, float64) color.RGBA { return color.RGBA{A: 255} }, colorScene))

	measured, err := measureColors(t.Context(), directory)

	if err != nil || measured != (measuredColors{pictures: 104}) {
		t.Errorf("measured = %+v, %v, want the 104 lit pictures and all of them in color", measured, err)
	}
}

func TestTheNarrowestTilesAreMeasured(t *testing.T) {
	directory := t.TempDir()
	drawTiles(t, directory, 40, grayScene)
	writeFile(t, filepath.Join(directory, "320 - 10x10", "0.jpg"), "not a picture")
	writeFile(t, filepath.Join(directory, "notes", "0.jpg"), "not a picture")

	measured, err := measureColors(t.Context(), directory)

	if err != nil || measured.colorless != 40 {
		t.Errorf("measured = %+v, %v, want the 40 pictures of the narrow tiles", measured, err)
	}
}

func TestAGraySheetIsReadLikeAnyOther(t *testing.T) {
	directory := t.TempDir()
	sheet := image.NewGray(image.Rect(0, 0, drawnGrid*drawnWidth, drawnGrid*drawnHeight))
	for at := range sheet.Pix {
		sheet.Pix[at] = uint8(60 + at%120)
	}
	folder := filepath.Join(directory, drawnLayout)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	writeSheet(t, filepath.Join(folder, "0.jpg"), sheet)

	measured, err := measureColors(t.Context(), directory)

	if err != nil || measured != (measuredColors{pictures: drawnSheet, colorless: drawnSheet}) {
		t.Errorf("measured = %+v, %v, want a sheet of pictures with no color", measured, err)
	}
}

// Tiles can come from any program, so every sheet that can't be measured is an
// error with its number, and never a verdict on the film.
func TestTilesThatCannotBeMeasuredAreAnError(t *testing.T) {
	cases := []struct {
		name string
		draw func(t *testing.T, directory string)
	}{
		{"no directory", func(*testing.T, string) {}},
		{"no layout folder", func(t *testing.T, directory string) { writeFile(t, filepath.Join(directory, "0.jpg"), "") }},
		{"no sheets", func(t *testing.T, directory string) {
			writeFile(t, filepath.Join(directory, "96 - 10x10", "a.txt"), "")
		}},
		{"a broken sheet", func(t *testing.T, directory string) {
			drawTiles(t, directory, 100, grayScene)
			writeFile(t, filepath.Join(directory, drawnLayout, "1.jpg"), "not a picture")
		}},
		{"a sheet too small for its grid", func(t *testing.T, directory string) {
			folder := filepath.Join(directory, "96 - 100x100")
			writeFile(t, filepath.Join(folder, "a.txt"), "")
			writeSheet(t, filepath.Join(folder, "0.jpg"), image.NewGray(image.Rect(0, 0, 960, 540)))
		}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			directory := filepath.Join(t.TempDir(), "film.trickplay")
			test.draw(t, directory)

			if measured, err := measureColors(t.Context(), directory); err == nil {
				t.Errorf("measured = %+v, want an error", measured)
			}
		})
	}
}

// The first bytes of a JPEG in color, up to the end of its frame header.
func jpegHeader(frame byte, width, height int, components byte) []byte {
	return []byte{
		0xff, 0xd8,
		0xff, frame, 0x00, 0x11, 0x08, byte(height >> 8), byte(height), byte(width >> 8), byte(width), components,
		0x01, 0x22, 0x00, 0x02, 0x11, 0x00, 0x03, 0x11, 0x00,
	}
}

// A sheet that would not fit in the memory of the container ends the container
// with no attempt, so the next Job would meet it again. The header here is the
// whole file, so an error of any other kind says that the decoder ran.
func TestASheetThatWouldNotFitIsRefusedBeforeItIsDecoded(t *testing.T) {
	cases := []struct {
		name          string
		frame         byte
		width, height int
		components    byte
		want          error
	}{
		{"one of 6 GB", baselineFrame, 65500, 65500, 3, errLargeSheet},
		{"one just over the limit", baselineFrame, 3200, 3201, 3, errLargeSheet},
		{"a small progressive one", progressiveFrame, 960, 540, 3, errCostlySheet},
		{"a small one in four inks", baselineFrame, 960, 540, 4, errCostlySheet},
		{"one at the limit, which goes to the decoder", baselineFrame, 3200, 3200, 3, io.ErrUnexpectedEOF},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			directory := filepath.Join(t.TempDir(), "film.trickplay")
			writeFile(t, filepath.Join(directory, "96 - 10x10", "0.jpg"), string(jpegHeader(test.frame, test.width, test.height, test.components)))

			if _, err := measureColors(t.Context(), directory); !errors.Is(err, test.want) {
				t.Errorf("err = %v, want %v", err, test.want)
			}
		})
	}
}

func TestAStoppedRunMeasuresNothing(t *testing.T) {
	directory := t.TempDir()
	drawTiles(t, directory, 10, grayScene)

	ctx, stop := context.WithCancel(t.Context())
	stop()

	if _, err := measureColors(ctx, directory); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want the reason the run stopped", err)
	}
}

// The numbered files are the sheets, in the order ffmpeg wrote them. A name
// that is not a number, and a directory, are neither.
func TestTheSheetsOfARunAreItsNumberedFiles(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"0.jpg", "2.jpg", "10.jpg", "cover.jpg", "notes.txt"} {
		writeFile(t, filepath.Join(dir, name), "sheet")
	}
	writeFile(t, filepath.Join(dir, "0.jpg.d", "inside"), "not a sheet")

	sheets, err := sheetsIn(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sheets, []string{"0.jpg", "2.jpg", "10.jpg"}) {
		t.Errorf("sheets = %v, want the numbered files in number order", sheets)
	}
	if _, err := sheetsIn(filepath.Join(dir, "gone")); err == nil {
		t.Error("a directory that is not there read as no sheets, want an error")
	}
}
