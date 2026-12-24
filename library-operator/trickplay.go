package main

// The trickplay fact: the gap of videos with a length and no tiles beside
// them, the ffmpeg pass over one of them, and the sheets created where none
// exist. The fact asks no provider, because the file alone answers it, and
// it writes nothing into the .nfo. It runs in a worker Job of its own
// (factworkers.go), because one title decodes for minutes.

import (
	"context"
	"os"
	"path/filepath"
	"time"
)

// The name of the container that runs this fact, which is the fact's name, as
// every worker container's is.
const trickplayContainerName = factTrickplay

// How much memory this container may take, and the share of a core it asks
// for. Both are above the scanner's, because ffmpeg decodes a video where
// every other container reads rows and files. Each decoder thread holds
// frames, so the peak grows with the frame size and with decoderThreads,
// which does not depend on the node. The limit leaves room for a 4K file.
const (
	trickplayMemoryLimit = "768Mi"
	trickplayCPURequest  = "500m"
)

// The trickplay worker. It runs where the Library turns the fact on, on the
// image that holds ffmpeg, and it decodes on the render node its claim
// allocates where the Library names a ResourceClaimTemplate. With no template
// it decodes in software.
var trickplayWorker = factWorker{
	fact:    factTrickplay,
	enabled: func(library *Library) bool { return library.Spec.Trickplay.Enabled },
	image:   func(images jobImages) string { return images.ffmpeg },
	resources: func(library *Library) ResourceRequirements {
		return library.Spec.containerResources(factTrickplay)
	},
	gpuClaimTemplate: func(library *Library) string { return library.Spec.Trickplay.GPUResourceClaimTemplate },
	parallelism:      func(library *Library) int { return podsOf(library.Spec.Trickplay.Parallelism) },
	videosPerJob:     func(library *Library) int { return library.Spec.Trickplay.VideosPerJob },
	work:             func(ctx context.Context, run *factWorkerRun, item workItem) { run.trickplayOne(ctx, item) },
}

// The gap. A feature the probe gave a length to, with no trickplay directory
// beside it in the catalog, outside the retry window. The scanner writes the
// column from the directory it finds, so the tiles this fact writes close the
// gap on the next walk.
//
// An HDR video with tiles and no found attempt is a gap as well. The walk
// drops the found attempt of tiles made without the current tone mapping
// (settlefacts.go), and the video keeps its tiles in the catalog until the
// worker has better ones. An HDR video that has only another tool's tiles is
// in the gap once, and the worker's visit records that they stay.
//
// A video whose role is not the feature is no gap, because a player reads a
// thumbnail track while a person scrubs a title, and a trailer, an extra, a
// sample, or a theme is not a title.
//
// The query selects the columns of a workItem, so the rows are the worker's
// gap as they are.
func trickplayGapSQL() string {
	return `SELECT path, size_bytes, duration_ms, arrived FROM files ` +
		`WHERE library = ?1 AND type = '` + fileTypeVideo + `' AND present = 1 ` +
		`AND role = '` + fileRolePrimary + `' ` +
		`AND duration_ms > 0 AND video_codec != '' ` +
		`AND ` + gapClause(factTrickplay, "path", `trickplay = '' `+
		`OR (path IN (`+hdrVideosSQL+`) AND path NOT IN (SELECT item FROM attempts WHERE library = ?1 `+
		`AND `+attemptFactColumn+` = '`+factTrickplay+`' AND result = '`+attemptFound+`'))`)
}

// One file. The volume is read before ffmpeg runs, because a directory that
// landed since the last walk is the answer already and costs no decode, and
// the ledger records that the tiles were already there.
//
// A directory older than the second a new file took this path is the
// exception. Jellyfin writes its tiles after it reads a file, and so does
// this worker, so a directory made at or after that second was made from the
// file that is here now, whoever made it, and the worker keeps it. A
// directory made before it was made from the earlier file, and its thumbnails
// sit at that encode's times, so the worker decodes this file and replaces the
// whole directory.
//
// The tiles of an HDR video that this worker made without the current tone
// mapping are the other exception (trickplaytones.go). The worker replaces
// them only if the directory did not change during the decode.
//
// Those tiles stay on the volume when the decode does not finish, so the video
// would come back each day for a decode that fails. The attempt is therefore
// in the ledger before the decode starts, for a decode that the kernel ends
// with the whole container, and a ledger that takes no write gets no decode.
// The first unfinished decode is an error, and the second in a row is a miss,
// which holds for the long window.
func (w *factWorkerRun) trickplayOne(ctx context.Context, gap workItem) bool {
	absolute := filepath.Join(w.root, gap.Path)
	folder, entry := likenFolderFor(w.kind, absolute)
	target := trickplayDirectory(absolute)
	earlier, err := earlierFileAt(w.kind, absolute)
	if err != nil {
		w.logf("could not read the probe record of %s: %v", w.named(absolute), err)
		w.record(folder, entry, "", attemptError)
		return false
	}
	held, err := w.heldTiles(folder, entry, target)
	if err != nil {
		w.logf("could not read the ledgers of %s: %v", w.named(absolute), err)
		w.record(folder, entry, "", attemptError)
		return false
	}
	replacing := madeBefore(target, earlier)
	if dirExists(target) && !replacing && held.made == 0 {
		if w.dropTrickplayMap(filepath.Join(target, trickplayTilesFolder())) {
			w.logf("removed the trickplay map beside the sheets of %s", w.named(absolute))
		}
		w.record(folder, entry, artProviderExisting, attemptFound)
		return false
	}
	if replacing {
		w.logf("replacing the trickplay of %s, which was made from the file its path held before", w.named(absolute))
	}
	retoning := !replacing && held.made > 0
	if retoning {
		w.logf("replacing the trickplay of %s, an HDR video, which was made without the current tone mapping",
			w.named(absolute))
		earlier = held.made + 1
		if w.recordReason(folder, entry, "", held.unfinished, retoneUnfinished()) != nil {
			return false
		}
	}
	// The line goes out before the decode, because a decode of a feature
	// runs for minutes with nothing else to say, and it names the decoder,
	// because nothing else in the log says whether the GPU took the work.
	w.logf("tiling %s, %s long, %s", w.named(absolute), gap.duration().Round(time.Second), decoderName())
	result := w.buildTrickplay(ctx, absolute, target, held.source, earlier)
	stopped := result == attemptError && ctx.Err() != nil
	if retoning && result == attemptError && !stopped {
		return false
	}
	// A pod that is told to stop, as when its node drains, ends its decode, and
	// that says nothing about the video. An error attempt would hold the video
	// for a day and turn away the pod that takes this one's place. The attempt
	// of a video that is made again was written before the decode, so the stop
	// takes the place of that one.
	if stopped && !retoning {
		w.logf("stopped in the middle of %s, which stays for the next worker", w.named(absolute))
		return false
	}
	w.record(folder, entry, "", result)
	return result == attemptFound
}

// What the worker knows of one video and its tiles before it decodes.
type heldTiles struct {
	source tileSource
	// The second the tiles were made, where they need the current tone
	// mapping. It is zero for a video with no tiles, an SDR video, tiles of the
	// current version, and tiles that are not this worker's to replace.
	made int64
	// The result that stands if this decode of such a video does not finish.
	unfinished string
}

func (w *factWorkerRun) heldTiles(folder, entry, target string) (heldTiles, error) {
	record, err := probeRecordOf(folder, entry)
	if err != nil {
		return heldTiles{}, err
	}
	held := heldTiles{source: record.tileSource(), unfinished: attemptError}
	if held.source.tones == "" || !tiledByFFmpeg(target) {
		return held, nil
	}
	ledger, err := readLikenLedger(folder, factTrickplay)
	if err != nil {
		return heldTiles{}, err
	}
	last := ledger.attemptAt(entry)
	if last.ToneMapping >= toneMapping {
		return held, nil
	}
	if last.Reason == retoneUnfinished() {
		held.unfinished = attemptNothing
	}
	info, err := os.Stat(target)
	if err != nil {
		return heldTiles{}, err
	}
	held.made = info.ModTime().Unix()
	return held, nil
}

// The decode and the write. ffmpeg writes its sheets under a staging name that
// carries the temporary mark, and one rename lands the whole tree, so the
// directory a player reads holds every sheet of the title or does not exist. A
// run that ends before the rename leaves the staging alone on the volume, and
// the run that follows it clears that staging first. The landing takes the
// place of a directory older than earlier and keeps any other. That is a
// directory made from the file the path held before, or one made without the
// current tone mapping.
func (w *factWorkerRun) buildTrickplay(ctx context.Context, input, target string, source tileSource, earlier int64) string {
	staging, err := w.writer.stageTree(target)
	if err != nil {
		w.logf("could not stage the trickplay of %s: %v", w.named(input), err)
		return attemptError
	}
	defer func() {
		if err := w.writer.removeTemporaryTree(staging); err != nil {
			w.logf("could not clear %s: %v", w.named(staging), err)
		}
	}()

	sheets, result := w.stageTrickplay(ctx, input, staging, source)
	if result != attemptFound {
		return result
	}
	landed, err := w.writer.replaceEarlierTree(target, earlier)
	if err != nil {
		// The new tiles can be in place although the old ones could not be
		// cleared, and then the video has its tiles.
		w.logf("could not write %s, or clear what it replaced: %v", w.named(target), err)
		if !landed {
			return attemptError
		}
	}
	if landed {
		w.logf("wrote %d trickplay sheets under %s", sheets, w.named(target))
	}
	return attemptFound
}

// The staged tree, which is the whole directory a player reads. ffmpeg tiles
// its sheets straight into the folder that states the width and the grid, so
// no sheet is ever read back to be written again, and nothing else goes in
// the folder: a player reads the geometry off the folder's name.
func (w *factWorkerRun) stageTrickplay(ctx context.Context, input, staging string, source tileSource) (int, string) {
	tiles := filepath.Join(staging, trickplayTilesFolder())
	if err := os.MkdirAll(tiles, volumeDirectoryPerm); err != nil {
		w.logf("could not stage the trickplay of %s: %v", w.named(input), err)
		return 0, attemptError
	}
	// A decode in software that ffmpeg refuses is the file's own state, and
	// not a fault of the run, so it is a miss with a date and the long window
	// applies: a file that will not decode today will not decode tomorrow. A
	// run a signal ended is an error, and the error window applies.
	if err := w.decodeSheets(ctx, input, staging, tiles, source); err != nil {
		w.logf("could not tile %s: %v", w.named(input), err)
		if ffmpegRefused(err) {
			return 0, attemptNothing
		}
		return 0, attemptError
	}
	sheets, err := sheetsIn(tiles)
	if err != nil {
		w.logf("could not read the sheets of %s: %v", w.named(input), err)
		return 0, attemptError
	}
	if len(sheets) == 0 {
		w.logf("ffmpeg read no frame of %s", w.named(input))
		return 0, attemptNothing
	}
	return len(sheets), attemptFound
}

// The decode, on the render node where the pod holds one. A decode the render
// node refuses runs again in software: VA-API decodes only the codecs the GPU
// supports, and ffmpeg does not fall back by itself for each of them
// (ffmpegSheets says which). A refusal on the render node is a fact about the
// GPU and not about the file, so it records no miss. The sheets the refused
// decode wrote cover only the start of the file, so the staging tree is
// cleared through the writer and staged again before the software decode
// writes its own. A run that was stopped does not decode again.
func (w *factWorkerRun) decodeSheets(ctx context.Context, input, staging, tiles string, source tileSource) error {
	node := renderNode()
	err := ffmpegSheets(ctx, input, tiles, node, source)
	if err == nil || node == "" || ctx.Err() != nil {
		return err
	}
	w.logf("the decode of %s on the render node failed, and runs again with a software decode: %v",
		w.named(input), err)
	if err := w.writer.removeTemporaryTree(staging); err != nil {
		return err
	}
	if err := os.MkdirAll(tiles, volumeDirectoryPerm); err != nil {
		return err
	}
	return ffmpegSheets(ctx, input, tiles, "", source)
}

// The map of one layout folder, removed where it exists. A removal the volume
// refuses is logged and changes no attempt, because the sheets beside it are
// still the answer.
func (w *factWorkerRun) dropTrickplayMap(layout string) bool {
	path := filepath.Join(layout, trickplayMapName)
	present, _ := fileExists(path)
	if !present {
		return false
	}
	if err := w.writer.removeTrickplayMap(path); err != nil {
		w.logf("could not remove %s: %v", w.named(path), err)
		return false
	}
	return true
}
