package main

// The appearances fact: which credited person is on screen at each second
// of a feature, the first step of plan 75. The gap is the features whose cast
// can be matched and that hold no answer. The worker is the program in
// appearances/, which writes the answer to .liken/appearances.yaml beside the
// file (appearancesledger.go). The fact
// asks no provider and writes nothing into the .nfo. It runs in a worker Job
// of its own (factworkers.go), because detect decodes a whole feature.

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

// The gap. A feature the probe gave a length to, whose title credits an actor
// with a headshot, with no answer: no found attempt, and no attempt inside
// its window. An episode's cast is its series' cast, because the credits fact
// credits the series. A title with no headshot in its cast is no gap, because
// no face in it can be named, and the gap opens when the headshot lands.
//
// A found attempt closes the file until the file is replaced, because the
// faces of one file do not change. The walk drops the attempt of a replaced
// file (settlefacts.go), and the gap opens again. A miss is asked again after
// the dated window, and an error after a day.
//
// The query selects the columns of a workItem, so the rows are the worker's
// gap as they are.
func appearancesGapSQL() string {
	return `SELECT path, size_bytes, duration_ms, arrived FROM files ` +
		`WHERE library = ?1 AND type = '` + fileTypeVideo + `' AND present = 1 ` +
		`AND role = '` + fileRolePrimary + `' ` +
		`AND duration_ms > 0 AND video_codec != '' ` +
		`AND path IN (SELECT path FROM file_items WHERE library = ?1 AND item IN (` +
		castTitlesSQL() + ` UNION ALL SELECT id FROM episodes WHERE library = ?1 AND series IN (` +
		castTitlesSQL() + `))) ` +
		`AND ` + gapClause(factAppearances, "path",
		`path NOT IN (SELECT item FROM attempts WHERE library = ?1 AND `+attemptFactColumn+
			` = '`+factAppearances+`' AND result = '`+attemptFound+`')`)
}

// The titles that credit at least one actor whose entry holds a headshot.
func castTitlesSQL() string {
	return `SELECT c.item FROM credits AS c JOIN contributors AS p ` +
		`ON p.library = c.library AND p.path = c.contributor ` +
		`WHERE c.library = ?1 AND c.part = '` + creditPartActor + `' AND p.headshot = 1`
}
