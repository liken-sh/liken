package main

// The titles fact: the text on screen in each second of the end of a video,
// which is what the end titles are placed from (plan 96). The gap is the main
// videos with a length and no reading. The worker is the program in titles/,
// which writes the reading to .liken/titles/<file>.jsonl beside the file. The
// fact asks no provider and writes nothing into the .nfo. It runs in a worker
// Job of its own (factworkers.go), because the read decodes minutes of every
// video.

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
