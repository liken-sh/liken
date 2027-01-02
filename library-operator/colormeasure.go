package main

// colormeasure.go measures from a video's trickplay tiles whether its pictures
// have color (plan 112). One picture has none when its color follows from its
// lightness alone. That covers a gray picture, and also a sepia print and a
// blue night tint, where every gray has one tint everywhere in the picture.
// The amount of color alone would put such a print beside a color film that
// was drained until little is left.

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const (
	// The version of the measurement. A change to how one picture is measured
	// raises it, and the walk then opens the gap of every film measured before.
	colorMeasurement = 1

	// Each picture is averaged down to this many cells before it is measured,
	// which removes the noise of the grain and of the JPEG blocks.
	colorCellsWide = 64
	colorCellsHigh = 36

	// The mean lightness, of 100, that a picture needs to count. A fade and
	// the empty end of the last sheet are below it.
	litPicture = 4.0
	// The lightness below which one cell is black, as the bars of a wide film
	// are. A black cell has no color to measure in any film.
	blackCell = 2.0
	// The mean distance from the picture's own tint under which the picture has
	// no color. The distance is in the Lab color space, where about 2 is the
	// smallest difference that a person sees. A strong tint is less even than a
	// weak one, because the JPEG stores color at half the resolution of light,
	// so the distance may also be this share of the tint's own strength.
	colorlessDistance = 1.0
	colorlessShare    = 0.18

	// The most pixels one sheet may have. A sheet comes from any program that
	// can write to the volume, and its size is known before it is decoded. This
	// takes a ten by ten sheet of thumbnails 320 pixels wide in any shape up to
	// a square.
	mostSheetPixels     = 3200 * 3200
	mostSheetComponents = 3

	// The second byte of the marker that starts the frame header of a JPEG,
	// for the first and the last of the three kinds that image/jpeg decodes.
	baselineFrame    = 0xc0
	progressiveFrame = 0xc2
)

// The error of a tile directory with no folder that a program wrote sheets
// into.
var errNoSheets = errors.New("the tile directory has no sheets")

// The error of a JPEG that takes far more memory to decode than its size
// says, and that no program that makes tiles writes. The decoder holds every
// coefficient of a progressive one at once, and it makes a second copy of one
// in the four inks of a printer.
var errCostlySheet = errors.New("the sheet is a progressive JPEG or one in four inks")

// The error of a sheet over mostSheetPixels.
var errLargeSheet = errors.New("the sheet is larger than any tile layout")

// The grid of a layout folder, whose name is <width> - <columns>x<rows>.
type sheetLayout struct {
	folder        string
	width         int
	columns, rows int
}

// The narrowest layout in a tile directory, because the measurement averages
// the pictures down and a wider one says no more.
func narrowestLayout(directory string) (sheetLayout, error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return sheetLayout{}, err
	}
	var best sheetLayout
	for _, entry := range entries {
		layout := sheetLayout{folder: filepath.Join(directory, entry.Name())}
		read, _ := fmt.Sscanf(entry.Name(), "%d - %dx%d", &layout.width, &layout.columns, &layout.rows)
		if read != 3 || layout.width < 1 || layout.columns < 1 || layout.rows < 1 || !entry.IsDir() {
			continue
		}
		if best.folder == "" || layout.width < best.width {
			best = layout
		}
	}
	if best.folder == "" {
		return sheetLayout{}, errNoSheets
	}
	return best, nil
}

// What the tiles of one video show: how many of its pictures are lit enough to
// count, and how many of those have no color.
type measuredColors struct {
	pictures  int
	colorless int
}

// measureColors reads every sheet of one video, one at a time.
func measureColors(ctx context.Context, directory string) (measuredColors, error) {
	layout, err := narrowestLayout(directory)
	if err != nil {
		return measuredColors{}, err
	}
	sheets, err := sheetsIn(layout.folder)
	if err != nil {
		return measuredColors{}, err
	}
	if len(sheets) == 0 {
		return measuredColors{}, errNoSheets
	}
	var measured measuredColors
	for _, sheet := range sheets {
		if err := ctx.Err(); err != nil {
			return measuredColors{}, err
		}
		if err := measured.addSheet(filepath.Join(layout.folder, sheet), layout); err != nil {
			return measuredColors{}, fmt.Errorf("sheet %s: %w", sheet, err)
		}
	}
	return measured, nil
}

func (m *measuredColors) addSheet(path string, layout sheetLayout) error {
	sheet, err := decodeSheet(path)
	if err != nil {
		return err
	}
	bounds := sheet.Bounds()
	width, height := bounds.Dx()/layout.columns, bounds.Dy()/layout.rows
	if width < colorCellsWide || height < colorCellsHigh {
		return fmt.Errorf("a sheet of %dx%d pixels is too small for a grid of %dx%d",
			bounds.Dx(), bounds.Dy(), layout.columns, layout.rows)
	}
	for row := range layout.rows {
		for column := range layout.columns {
			corner := bounds.Min.Add(image.Pt(column*width, row*height))
			colorless, lit := isColorless(sheet, image.Rectangle{Min: corner, Max: corner.Add(image.Pt(width, height))})
			if lit {
				m.pictures++
			}
			if colorless {
				m.colorless++
			}
		}
	}
	return nil
}

func decodeSheet(path string) (image.Image, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	frame, err := readFrameHeader(bufio.NewReader(file))
	if err != nil {
		return nil, err
	}
	if frame.progressive || frame.components > mostSheetComponents {
		return nil, errCostlySheet
	}
	if frame.width > mostSheetPixels/max(frame.height, 1) {
		return nil, fmt.Errorf("%w: %dx%d pixels", errLargeSheet, frame.width, frame.height)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	return jpeg.Decode(file)
}

// What the frame header of a JPEG states.
type frameHeader struct {
	progressive   bool
	width, height int
	// One for gray, three for color, and four for the inks of a printer.
	components int
}

// readFrameHeader reads the markers of a JPEG up to its frame header. The
// DecodeConfig of image/jpeg gives the size and not the kind of the frame.
// Each segment before the header states its own length.
func readFrameHeader(sheet *bufio.Reader) (frameHeader, error) {
	if _, err := sheet.Discard(2); err != nil {
		return frameHeader{}, err
	}
	for {
		if _, err := sheet.ReadBytes(0xff); err != nil {
			return frameHeader{}, err
		}
		marker, err := sheet.ReadByte()
		for err == nil && marker == 0xff {
			marker, err = sheet.ReadByte()
		}
		if err != nil {
			return frameHeader{}, err
		}
		var length [2]byte
		if _, err := io.ReadFull(sheet, length[:]); err != nil {
			return frameHeader{}, err
		}
		if marker >= baselineFrame && marker <= progressiveFrame {
			// One byte of precision, the height, the width, and the components.
			var stated [6]byte
			_, err := io.ReadFull(sheet, stated[:])
			return frameHeader{progressive: marker == progressiveFrame,
				height: int(binary.BigEndian.Uint16(stated[1:])), width: int(binary.BigEndian.Uint16(stated[3:])),
				components: int(stated[5])}, err
		}
		if _, err := sheet.Discard(max(int(binary.BigEndian.Uint16(length[:]))-2, 0)); err != nil {
			return frameHeader{}, err
		}
	}
}

// One cell of a picture in the Lab color space.
type labCell struct{ l, a, b float64 }

// isColorless fits the picture's tint as a curve over its lightness, and
// answers whether its cells are near that curve on average. lit is false for a
// picture too dark to say.
func isColorless(sheet image.Image, at image.Rectangle) (colorless, lit bool) {
	var cells [colorCellsWide * colorCellsHigh]labCell
	held := cells[:0]
	total := 0.0
	for row := range colorCellsHigh {
		for column := range colorCellsWide {
			cell := labOf(cellMean(sheet, image.Rect(
				at.Min.X+column*at.Dx()/colorCellsWide, at.Min.Y+row*at.Dy()/colorCellsHigh,
				at.Min.X+(column+1)*at.Dx()/colorCellsWide, at.Min.Y+(row+1)*at.Dy()/colorCellsHigh)))
			total += cell.l
			if cell.l >= blackCell {
				held = append(held, cell)
			}
		}
	}
	if total/float64(len(cells)) < litPicture {
		return false, false
	}
	a, b := fitTint(held)
	var distance, tintA, tintB float64
	for _, cell := range held {
		distance += math.Hypot(cell.a-a.at(cell.l), cell.b-b.at(cell.l))
		tintA += cell.a
		tintB += cell.b
	}
	count := float64(len(held))
	allowed := max(colorlessDistance, colorlessShare*math.Hypot(tintA, tintB)/count)
	return distance/count < allowed, true
}

// The mean of one cell as red, green, and blue from 0 to 255. A mean of the
// JPEG's own components is the mean of the colors, because the one is a linear
// change of the other.
func cellMean(sheet image.Image, at image.Rectangle) (r, g, b float64) {
	var y, cb, cr, count int
	switch sheet := sheet.(type) {
	case *image.YCbCr:
		for py := at.Min.Y; py < at.Max.Y; py++ {
			for px := at.Min.X; px < at.Max.X; px++ {
				chroma := sheet.COffset(px, py)
				y += int(sheet.Y[sheet.YOffset(px, py)])
				cb += int(sheet.Cb[chroma])
				cr += int(sheet.Cr[chroma])
				count++
			}
		}
	default:
		// The other kind of JPEG here is a gray one, which reads slowly. No
		// tiling program writes it.
		for py := at.Min.Y; py < at.Max.Y; py++ {
			for px := at.Min.X; px < at.Max.X; px++ {
				red, green, blue, _ := sheet.At(px, py).RGBA()
				r, g, b = r+float64(red>>8), g+float64(green>>8), b+float64(blue>>8)
				count++
			}
		}
		return r / float64(count), g / float64(count), b / float64(count)
	}
	size := float64(count)
	light, blue, red := float64(y)/size, float64(cb)/size-128, float64(cr)/size-128
	return light + 1.402*red, light - 0.344136*blue - 0.714136*red, light + 1.772*blue
}

// The Lab color of one sRGB color, with the white point D65.
func labOf(r, g, b float64) labCell {
	red, green, blue := linearLight(r), linearLight(g), linearLight(b)
	x := labCurve((0.4124*red + 0.3576*green + 0.1805*blue) / 0.9505)
	y := labCurve(0.2126*red + 0.7152*green + 0.0722*blue)
	z := labCurve((0.0193*red + 0.1192*green + 0.9505*blue) / 1.089)
	return labCell{l: 116*y - 16, a: 500 * (x - y), b: 200 * (y - z)}
}

func linearLight(value float64) float64 {
	value = min(max(value/255, 0), 1)
	if value <= 0.04045 {
		return value / 12.92
	}
	return math.Pow((value+0.055)/1.055, 2.4)
}

func labCurve(value float64) float64 {
	if value <= 0.008856 {
		return 7.787*value + 16.0/116
	}
	return math.Cbrt(value)
}

// A tint as a square curve over the lightness.
type tintCurve [3]float64

func (c tintCurve) at(lightness float64) float64 {
	x := centered(lightness)
	return c[0] + x*(c[1]+x*c[2])
}

// The lightness from -1 to 1, which keeps the sums of the fit of one size.
func centered(lightness float64) float64 { return lightness/50 - 1 }

// fitTint is the least squares fit of both parts of the tint. The small number
// on the diagonal answers a picture of one lightness, which has no one curve.
func fitTint(cells []labCell) (a, b tintCurve) {
	var powers [5]float64
	var sumA, sumB tintCurve
	for _, cell := range cells {
		x, power := centered(cell.l), 1.0
		for at := range powers {
			if at < len(sumA) {
				sumA[at] += power * cell.a
				sumB[at] += power * cell.b
			}
			powers[at] += power
			power *= x
		}
	}
	var system [3][5]float64
	for row := range system {
		for column := range 3 {
			system[row][column] = powers[row+column]
		}
		system[row][row] += 1e-3
		system[row][3], system[row][4] = sumA[row], sumB[row]
	}
	for pivot := range system {
		for row := range system {
			if row == pivot {
				continue
			}
			factor := system[row][pivot] / system[pivot][pivot]
			for column := pivot; column < 5; column++ {
				system[row][column] -= factor * system[pivot][column]
			}
		}
	}
	for row := range system {
		a[row], b[row] = system[row][3]/system[row][row], system[row][4]/system[row][row]
	}
	return a, b
}

// The extension of a trickplay sheet.
const sheetExtension = ".jpg"

// The sheets of one folder, in the order of their numbers. A name that is
// not a number is not a sheet.
func sheetsIn(directory string) ([]string, error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || filepath.Ext(name) != sheetExtension {
			continue
		}
		if _, err := strconv.Atoi(strings.TrimSuffix(name, sheetExtension)); err != nil {
			continue
		}
		names = append(names, name)
	}
	slices.SortFunc(names, func(a, b string) int { return sheetIndex(a) - sheetIndex(b) })
	return names, nil
}

// A name that reached the list above parses, so a failure here is impossible
// and reads as the first sheet.
func sheetIndex(name string) int {
	index, _ := strconv.Atoi(strings.TrimSuffix(name, sheetExtension))
	return index
}
