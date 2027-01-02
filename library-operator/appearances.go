package main

// The appearances fact: which credited person is on screen at each second of a
// feature, the first step of plan 75. The gap is the features whose cast can
// be matched and that hold no answer. The worker is the program in
// appearances/, which writes the answer to .liken/appearances.yaml beside the
// file. The fact asks no provider and writes nothing into the .nfo. It runs in
// a worker Job of its own (factworkers.go), because detect decodes a whole
// feature.

// What the container asks for and the memory it may take. The limit covers
// the largest measured run with room to spare. A decode of every frame of a
// 4K HEVC film held 740 MB in the tool and ffmpeg together in software, and
// 460 MB with VA-API. The request is the CPU a decode with VA-API used on
// average, the tool and ffmpeg together: 270 CPU seconds in 167 seconds for
// a 1080p film, 1.6 cores, and 301 CPU seconds in 533 seconds for a 4K film,
// 0.6 cores, where the GPU's decode was the slower part. The CPU time per
// film is close to the same, so the request sets how fast a node works its
// share. A decode in software also keeps ffmpeg's two decode threads busy,
// and its CPU time was not measured. There is no CPU limit, so a run uses
// the idle cores of its node.
const (
	appearancesMemoryLimit = "1536Mi"
	appearancesCPURequest  = "1"
)

// The emptyDir the worker keeps the GPU's compiled kernels in. OpenVINO
// compiles the models' kernels for the GPU on its first start, which took
// seconds in the experiments, and reads them from this cache on every start
// after it. Each pod works one video, so the cache serves the detect pass
// and the match pass of that video, and each video pays one compile.
const appearancesScratch = "/var/cache/appearances"

// The appearances worker. It runs where the Library turns the fact on, on the
// image that holds the tool and the models, and it decodes and runs the
// models on the GPU its claim allocates where the Library names a
// ResourceClaimTemplate. With no template it does both on the CPU.
var appearancesWorker = factWorker{
	fact:    factAppearances,
	enabled: func(library *Library) bool { return library.Spec.Appearances.Enabled },
	image:   func(images jobImages) string { return images.appearances },
	resources: func(library *Library) ResourceRequirements {
		return library.Spec.containerResources(factAppearances)
	},
	gpuClaimTemplate: func(library *Library) string { return library.Spec.Appearances.GPUResourceClaimTemplate },
	parallelism:      func(library *Library) int { return podsOf(library.Spec.Appearances.Parallelism) },
	videosPerJob:     func(library *Library) int { return library.Spec.Appearances.VideosPerJob },
	scratch:          appearancesScratch,
	command:          []string{"/appearances", "worker"},
}
