package main

// The trickplay fact: the gap of videos with a length and no tiles beside
// them, and the worker that makes the tiles of one of them, which is the
// program in trickplay/. The fact asks no provider, because the file alone
// answers it, and it writes nothing into the .nfo. It runs in a worker Job
// of its own (factworkers.go), because one title decodes for minutes.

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
