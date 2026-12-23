package main

// trickplaytones.go is the tone mapping of the tiles of an HDR video, and how
// a volume whose tiles were made without it gets new ones. An HDR video
// stores its picture on a curve that covers a far wider range of brightness
// than a JPEG does, so a tile that keeps the values as they are looks gray
// and has little color. Every filter here runs on the frame that is already
// scaled to a tile, so its cost is small beside the decode. The filters run
// on the CPU, because a worker with no GPU makes tiles too. Plan 113 has the
// comparison with other filters and with the player's own renderer.

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// The version of the tone mapping, which the worker writes in the attempt of
// each video that has tiles. A found attempt of a lower version on an HDR
// video opens the trickplay gap again. So a change to the filters that a
// person can see raises this number, and the tiles of every HDR video are
// made once more.
const toneMapping = 1

// The map from linear light to the range of a tile. Linear light is in units
// of 203 cd/m², the level that BT.2408 gives white text and paper in an HDR
// picture, so that white is near a tile's own white. mobius keeps the shadows
// and compresses what is brighter. desat=0 keeps the color of a bright
// object, which the filter's default fades to white. The peak is 1000 cd/m²
// in the same units. It is stated because many files have no peak in their
// metadata, and because the filter reads the metadata in units of 100 cd/m².
//
// A JPEG is full range and its reader converts it with the BT.601 matrix, so
// the tile leaves in both.
const (
	toLinearLight     = "zscale=t=linear:npl=203,format=gbrpf32le"
	linearLightToTile = "zscale=p=bt709,tonemap=mobius:desat=0:peak=4.926," +
		"zscale=t=bt709:m=170m:r=pc,format=yuv420p"
)

// The base layer of Dolby Vision profile 5 is not BT.2020 color. Its three
// planes are Dolby's IPT, on the PQ curve, and the file's own metadata gives
// a curve for each scene that turns the stored planes into it. No filter that
// runs on the CPU reads that metadata. So these filters apply one fixed curve
// for all scenes, which is near the curves of the files it was fitted to, and
// then Dolby's own matrices. The brightness is close, and a scene can have a
// slight tint.
//
// mergeplanes names the planes I, P, and T as green, blue, and red, because
// geq computes red, green, and blue from each other only in an RGB format.
// geq then writes L, M, and S, still on the PQ curve. colorchannelmixer takes
// linear LMS to BT.2020 RGB. It accepts no coefficient above 2, so its
// coefficients are halved, and npl is half of 203 to make up for it.
const dolbyLayerToLinearLight = "format=yuv444p16le,mergeplanes=map0p=0:map1p=1:map2p=2:format=gbrp16le," +
	"geq=r='" + dolbyIntensity + "+0.0975*" + dolbyP + "+0.2052*" + dolbyT + ",0,1)'" +
	":g='" + dolbyIntensity + "-0.1139*" + dolbyP + "+0.1332*" + dolbyT + ",0,1)'" +
	":b='" + dolbyIntensity + "+0.0326*" + dolbyP + "-0.6769*" + dolbyT + ",0,1)'," +
	"setparams=colorspace=gbr:color_trc=smpte2084:color_primaries=bt2020:range=pc," +
	"zscale=t=linear:npl=101.5,format=gbrpf32le," +
	"colorchannelmixer=rr=1.6194:rg=-1.1628:rb=0.0434:gr=-0.3597:gg=0.9391:gb=-0.0795:br=-0.0014:bg=-0.0358:bb=0.5372"

// The fixed curve of each plane.
const (
	dolbyIntensity = "65535*clip(0.555*pow(g(X,Y)/65535,0.78)"
	dolbyP         = "(1.12*(b(X,Y)/65535-0.5)+0.049)"
	dolbyT         = "(1.12*(r(X,Y)/65535-0.5)+0.028)"
)

// The filters that turn a scaled frame of this stream into the colors of a
// tile, and empty for a stream that needs none. The probe's record decides.
//
// A stream with no transfer function in its record gets no filter, because
// nothing says that it is HDR. The exception is Dolby Vision with more than 8
// bits and no transfer function, which is how profile 5 is tagged. A Dolby
// Vision stream with an HDR10 or an HLG base layer has that layer's transfer
// function, and one with an SDR base layer has an SDR one, so each is treated
// as its base layer.
func (s probedStream) tones() string {
	switch {
	case s.Color.Transfer == transferPQ, s.Color.Transfer == transferHLG:
		return s.Color.tagged() + "," + toLinearLight + "," + linearLightToTile
	case s.DolbyVision && s.Color.Transfer == "" && s.Depth > 8:
		return dolbyLayerToLinearLight + "," + linearLightToTile
	}
	return ""
}

// The tags of the frame, stated in full. zscale refuses a frame whose matrix
// or primaries are missing. An HDR stream that does not state them, or states
// ones that no HDR video uses, is read as BT.2020, which HDR10 and HLG both
// require.
func (c probedColor) tagged() string {
	primaries, space := c.Primaries, c.Space
	if !slices.Contains([]string{"bt2020", "bt709", "smpte431", "smpte432"}, primaries) {
		primaries = "bt2020"
	}
	if !slices.Contains([]string{"bt2020nc", "bt709", "ictcp"}, space) {
		space = "bt2020nc"
	}
	// ICtCp is defined on BT.2020 alone, and zscale refuses it with any other
	// primaries.
	if space == "ictcp" {
		primaries = "bt2020"
	}
	return "setparams=color_trc=" + c.Transfer + ":color_primaries=" + primaries + ":colorspace=" + space
}

// The same rule over the streams table, for the gap.
const hdrVideosSQL = `SELECT path FROM streams WHERE library = ?1 AND kind = '` + fileTypeVideo + `' ` +
	`AND (color_transfer IN ('` + transferPQ + `', '` + transferHLG + `') ` +
	`OR (dolby_vision = 1 AND color_transfer = '' AND depth > 8))`

// What the tiles of one video are made from.
type tileSource struct {
	// The stream ffmpeg decodes, as its -map option names it, and empty where
	// no probe has read the file.
	stream string
	// The tone filters of that stream, and empty where it needs none.
	tones string
}

// The stream the tiles of a file are made from: the video stream with the
// most pixels, and the first of two equal ones. The record holds the streams
// in the file's own order. ffmpeg's own choice also weighs other things, such
// as the default flag, so the worker names the stream.
func (p probedFile) tileSource() tileSource {
	source, pixels := tileSource{}, 0
	for index, stream := range p.Streams {
		if stream.Kind == fileTypeVideo && stream.Width*stream.Height > pixels {
			pixels = stream.Width * stream.Height
			source = tileSource{stream: "0:" + strconv.Itoa(index), tones: stream.tones()}
		}
	}
	return source
}

// The probe's record of one video, and an empty record where the ledger holds
// none.
func probeRecordOf(folder, entry string) (probedFile, error) {
	ledger, err := readLikenLedger(folder, factProbe)
	if err != nil {
		return probedFile{}, err
	}
	record, _ := ledger.probeAt(entry)
	return record, nil
}

// The last attempt at one path, and an empty one where the ledger holds none.
func (l *likenLedger) attemptAt(path string) likenAttempt {
	for _, attempt := range l.Attempts {
		if attempt.Path == path {
			return attempt
		}
	}
	return likenAttempt{}
}

// The version that a trickplay attempt records, which describes the tiles on
// the volume. New tiles are of the current version. Tiles that stay keep a
// higher version, which a later release of this worker gave them. An error or
// a miss leaves the volume as it was, so it keeps the version it finds.
func (a likenAttempt) toneMappingAfter(result, provider string) int {
	switch {
	case result != attemptFound:
		return a.ToneMapping
	case provider == artProviderExisting:
		return max(a.ToneMapping, toneMapping)
	}
	return toneMapping
}

// Why an attempt stands at a video whose tiles were due to be made again. The
// version is in it, so a new version of the filters starts the count of the
// failures over.
func retoneUnfinished() string {
	return fmt.Sprintf("the tiles were not made again with tone mapping %d", toneMapping)
}

// The videos whose found attempt predates the current tone mapping. The walk
// matches them against the probe's records, because only an HDR video needs
// new tiles.
func (s likenDir) earlierTones(ledger likenLedger) []string {
	var paths []string
	for _, attempt := range ledger.Attempts {
		if attempt.Result == attemptFound && attempt.ToneMapping < toneMapping {
			paths = append(paths, s.itemOf(factTrickplay, attempt.Path))
		}
	}
	return paths
}

// Whether a tile directory is one this worker can replace: it holds this
// worker's layout folder and nothing else, and ffmpeg wrote the first sheet.
// Another tool can keep a second width beside that folder, and the landing
// replaces the whole directory. ffmpeg's JPEG encoder names its library,
// Lavc, in a comment at the start of each file. Jellyfin composes its sheets
// with Skia, so they have no such comment, and the worker keeps them. The
// ledger does not answer this: an attempt that found tiles on the volume
// reads the same whether this worker or another tool made them. So tiles that
// a person made with ffmpeg in this layout read as this worker's.
func tiledByFFmpeg(target string) bool {
	entries, err := os.ReadDir(target)
	if err != nil || len(entries) != 1 || entries[0].Name() != trickplayTilesFolder() {
		return false
	}
	file, err := os.Open(filepath.Join(target, trickplayTilesFolder(), "0"+sheetExtension))
	if err != nil {
		return false
	}
	defer file.Close()
	head, err := io.ReadAll(io.LimitReader(file, 256))
	return err == nil && bytes.Contains(head, []byte("Lavc"))
}

// The whole filter chain of the tiles: one frame of each interval, scaled to
// a tile, then the tone filters where the video needs any, and then the grid.
// The height follows the source's own aspect, rounded to an even number,
// which is what the JPEG encoder takes.
func tileFilters(tones string) string {
	filters := []string{
		fmt.Sprintf("fps=1/%d", int(trickplayInterval.Seconds())),
		fmt.Sprintf("scale=%d:-2", trickplayWidth),
	}
	if tones != "" {
		filters = append(filters, tones)
	}
	return strings.Join(append(filters, fmt.Sprintf("tile=%dx%d", trickplayColumns, trickplayRows)), ",")
}
