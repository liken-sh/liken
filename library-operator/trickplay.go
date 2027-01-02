package main

// The trickplay fact: the gap of videos with a length and no tiles beside
// them, and the worker that makes the tiles of one of them, which is the
// program in trickplay/. The fact asks no provider, because the file alone
// answers it, and it writes nothing into the .nfo. It runs in a worker Job
// of its own (factworkers.go), because one title decodes for minutes.

// The name of the container that runs this fact, which is the fact's name, as
// every worker container's is.
const trickplayContainerName = factTrickplay

// How much memory this container may take, and the share of a core it asks
// for. Both are above the scanner's, because ffmpeg decodes a video where
// every other container reads rows and files. Each decoder thread holds
// frames, so the peak grows with the frame size and with the worker's count of
// them, which does not depend on the node. The limit leaves room for a 4K file.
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
	command:          []string{"/trickplay"},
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
