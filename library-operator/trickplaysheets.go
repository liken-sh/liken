package main

// The trickplay layout: the folder name Jellyfin writes beside a video, and
// the one ffmpeg call that tiles the thumbnails into sheets. The layout is
// Jellyfin's, read off the lab's own volume on 2026-09-03: <video
// base>.trickplay/<width> - <columns>x<rows>/<index>.jpg, with the grid in
// the folder name and the sheets numbered from zero. A player reads the
// geometry off the folder name and the interval is Jellyfin's, so the folder
// holds the sheets and nothing else. See
// https://forum.jellyfin.org/t-trickplay-location and
// https://jellyfin.org/docs/general/server/media/trickplay-images/.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The four numbers of the layout. Ten seconds is Jellyfin's own interval, 320
// px is its thumbnail width, and ten by ten is its grid, so a player that
// reads one library reads both.
const (
	trickplayInterval = 10 * time.Second
	trickplayWidth    = 320
	trickplayColumns  = 10
	trickplayRows     = 10
)

// How many threads decode one video, in software and through VA-API. ffmpeg
// starts one for each core by default, and each one holds frames. On
// 2026-12-23 a 4K HEVC film took 990 MiB with 16 threads, above the
// container's limit, and at most 696 MiB with four.
const decoderThreads = 4

// The extension every sheet carries.
const sheetExtension = ".jpg"

// One file's bound, so a video the decoder will not finish cannot hold the
// container open. An hour is above the longest title the lab holds.
const ffmpegTimeout = time.Hour

// The directory the tiles of one video go beside it under, which is the file's
// own name with the extension replaced. names.go reads the same name back for
// the catalog's column.
func trickplayDirectory(absolute string) string {
	return strings.TrimSuffix(absolute, filepath.Ext(absolute)) + trickplayExtension
}

// The folder inside it, which states the width and the grid, so a second width
// is a second folder and neither reads the other's sheets.
func trickplayTilesFolder() string {
	return fmt.Sprintf("%d - %dx%d", trickplayWidth, trickplayColumns, trickplayRows)
}

// The one call that opens a video. One decode pass writes every sheet to its
// own file, so the frames of a whole title are never held in memory, and the
// container runs one of these at a time. node is the render node to decode
// on, and an empty node decodes in software. source names the stream
// it decodes and that stream's tone filters (trickplaytones.go).
func ffmpegSheets(ctx context.Context, input, directory, node string, source tileSource) error {
	timed, cancel := context.WithTimeout(ctx, ffmpegTimeout)
	defer cancel()

	filter := tileFilters(source.tones)
	arguments := []string{"-nostdin", "-loglevel", "error", "-threads", strconv.Itoa(decoderThreads)}
	// Plain -hwaccel vaapi decodes on the node and downloads the frames, so the
	// filter chain and the JPEG encode stay in software. ffmpeg does not fall
	// back to software for every codec the GPU cannot decode: with -hwaccel
	// vaapi it picks the AV1 decoder that only drives a GPU, and on a GPU with
	// no AV1 decode each frame fails. -xerror ends the run at the first decode
	// error, so such a file costs one error line and not one per frame, and
	// the caller decodes the file again in software. The software decode
	// carries on past a damaged frame, the way a player does.
	if node != "" {
		arguments = append(arguments, "-xerror", "-hwaccel", "vaapi", "-hwaccel_device", node)
	}
	arguments = append(arguments, "-i", input)
	if source.stream != "" {
		arguments = append(arguments, "-map", source.stream)
	}
	// ffmpeg reads the whole output path as a pattern, and not only the file's
	// name, so a percent sign in a title's folder is doubled to stand for itself.
	pattern := filepath.Join(strings.ReplaceAll(directory, "%", "%%"), "%d"+sheetExtension)
	arguments = append(arguments,
		"-an", "-sn", "-dn", "-vf", filter, "-qscale:v", "4",
		"-start_number", "0", "-f", "image2", pattern)
	command := exec.CommandContext(timed, "ffmpeg", arguments...)
	output, err := command.CombinedOutput()
	if err != nil {
		return fmt.Errorf("ffmpeg: %w: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

// What the log says about the decoder: the render node ffmpeg decodes on, or
// the software path where the machine holds none.
func decoderName() string {
	if node := renderNode(); node != "" {
		return "decoding on " + node
	}
	return "decoding in software"
}

// The directory the kernel puts a GPU's render nodes in, a variable so a test
// points the lookup at a directory of its own.
var renderNodeDirectory = "/dev/dri"

// The first render node of this machine, and an empty string where it holds
// none, which is the software path.
func renderNode() string {
	nodes, err := filepath.Glob(filepath.Join(renderNodeDirectory, "renderD*"))
	if err != nil || len(nodes) == 0 {
		return ""
	}
	return nodes[0]
}

// Whether ffmpeg ended the run itself, with an exit code, which is what it
// does for a file it cannot read. A run a signal ended, such as a kill for
// memory, has no exit code, and it says nothing about the file.
func ffmpegRefused(err error) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() >= 0
}

// The sheets one run left, in the order ffmpeg numbered them. A name that is
// not a number is not a sheet, so a stray file in the staging directory never
// becomes a tile.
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
