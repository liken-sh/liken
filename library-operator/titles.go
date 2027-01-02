package main

// The titles fact: the text on screen in each second of the end of a video,
// which is what the end titles are placed from (plan 96). The gap is the
// main videos with a length and no reading. The worker is the program in
// titles/, which writes the reading to .liken/titles/<file>.jsonl beside the
// file. The fact asks no provider and
// writes nothing into the .nfo. It runs in a worker Job of its own
// (factworkers.go), because the read decodes minutes of every video.

// What the container asks for and the memory it may take. Plan 96 holds the
// measured runs that the two values come from. The request is one core,
// because the tool runs the text models on two threads for part of each
// second of video and ffmpeg decodes beside it. There is no CPU limit, so a
// run uses the idle cores of its node.
const (
	titlesMemoryLimit = "1536Mi"
	titlesCPURequest  = "1"
)

// The titles worker. It runs where the Library turns the fact on, on the
// image that holds the tool and the text models. It decodes on the render
// node its claim allocates where the Library names a ResourceClaimTemplate,
// and in software with none. The text models run on the CPU in both cases,
// so the worker keeps no cache of GPU kernels and names no scratch
// directory.
var titlesWorker = factWorker{
	fact:    factTitles,
	enabled: func(library *Library) bool { return library.Spec.Titles.Enabled },
	image:   func(images jobImages) string { return images.titles },
	resources: func(library *Library) ResourceRequirements {
		return library.Spec.containerResources(factTitles)
	},
	gpuClaimTemplate: func(library *Library) string { return library.Spec.Titles.GPUResourceClaimTemplate },
	parallelism:      func(library *Library) int { return podsOf(library.Spec.Titles.Parallelism) },
	videosPerJob:     func(library *Library) int { return library.Spec.Titles.VideosPerJob },
	command:          []string{"/titles", "worker"},
}

// The gap. A main video the probe gave a length to, with no answer: no found
// attempt, and no attempt inside its window. Every such video is in the gap,
// with a mark from a database or with none, because a model places the end
// titles of a video that no database has a mark for.
//
// A found attempt closes the file until the file is replaced, because the
// text on screen in one file does not change. The walk drops the attempt of
// a replaced file (settlefacts.go), and the gap opens again. An error is
// asked again after a day.
//
// The query selects the columns of a workItem, so the rows are the worker's
// gap as they are.
func titlesGapSQL() string {
	return `SELECT path, size_bytes, duration_ms, arrived FROM files ` +
		`WHERE library = ?1 AND type = '` + fileTypeVideo + `' AND present = 1 ` +
		`AND role = '` + fileRolePrimary + `' ` +
		`AND duration_ms > 0 AND video_codec != '' ` +
		`AND ` + gapClause(factTitles, "path",
		`path NOT IN (SELECT item FROM attempts WHERE library = ?1 AND `+attemptFactColumn+
			` = '`+factTitles+`' AND result = '`+attemptFound+`')`)
}
