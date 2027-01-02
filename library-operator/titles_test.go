package main

import (
	"slices"
	"testing"
)

// The worker's Job runs the titles image, with the GPU claim where the
// Library names a template and no scratch volume.
func TestATitlesWorkerJob(t *testing.T) {
	cases := []struct {
		name     string
		template string
	}{
		{name: "in software"},
		{name: "on a render node", template: "decode"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			library := studioMovies()
			library.Spec.Titles = LibraryTitles{Enabled: true, GPUResourceClaimTemplate: test.template, Parallelism: 2}

			job := buildFactWorkerJob(library, titlesWorker,
				jobImages{programs: testProgramsImage, ffmpeg: testFFmpegImage, titles: testTitlesImage},
				testJobBus, "", enrichedRun(), 3, testNow)

			pod := job.Spec.Template.Spec
			container := pod.Containers[0]
			if container.Name != factTitles || container.Image != testTitlesImage || !slices.Equal(container.Command, []string{"/titles", "worker"}) {
				t.Errorf("container = %s on %s running %v, want the titles worker", container.Name,
					container.Image, container.Command)
			}
			if container.Resources.Limits["memory"] != titlesMemoryLimit || len(pod.Volumes) != 1 {
				t.Errorf("memory limit = %q with %d volumes, want %s and the library's volume alone",
					container.Resources.Limits["memory"], len(pod.Volumes), titlesMemoryLimit)
			}
			if *job.Spec.Parallelism != 2 {
				t.Errorf("parallelism = %d, want the Library's 2", *job.Spec.Parallelism)
			}
			claimed := len(pod.ResourceClaims) == 1 && pod.ResourceClaims[0].ResourceClaimTemplateName == "decode"
			if claimed != (test.template != "") {
				t.Errorf("claims = %+v, want the template: %v", pod.ResourceClaims, test.template != "")
			}
		})
	}
}
