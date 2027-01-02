package main

import (
	"slices"
	"testing"
)

// The appearances fact's gap, and the Job of its worker.

// The worker's Job runs the appearances image with the memory the measured
// runs need, an emptyDir for the GPU's kernel cache, and the GPU claim
// where the Library names a template.
func TestAnAppearancesWorkerJob(t *testing.T) {
	cases := []struct {
		name     string
		template string
	}{
		{name: "on the CPU"},
		{name: "on a GPU", template: "appearances-gpu"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			library := studioMovies()
			library.Spec.Appearances = LibraryAppearances{Enabled: true, GPUResourceClaimTemplate: test.template}

			pod := buildFactWorkerJob(library, appearancesWorker,
				jobImages{programs: testProgramsImage, ffmpeg: testFFmpegImage, appearances: testAppearancesImage},
				testJobBus, "", enrichedRun(), 3, testNow).Spec.Template.Spec

			container := pod.Containers[0]
			if container.Name != factAppearances || container.Image != testAppearancesImage ||
				!slices.Equal(container.Command, []string{"/appearances", "worker"}) {
				t.Errorf("container = %s on %s running %v, want the appearances worker", container.Name,
					container.Image, container.Command)
			}
			if container.Resources.Limits["memory"] != "1536Mi" {
				t.Errorf("memory limit = %q, want 1536Mi", container.Resources.Limits["memory"])
			}
			if len(pod.Volumes) != 2 || pod.Volumes[1].EmptyDir == nil ||
				!slices.ContainsFunc(container.VolumeMounts, func(m VolumeMount) bool {
					return m.Name == pod.Volumes[1].Name && m.MountPath == appearancesScratch
				}) {
				t.Errorf("volumes = %+v mounted at %+v, want the scratch emptyDir at %s",
					pod.Volumes, container.VolumeMounts, appearancesScratch)
			}
			claimed := len(pod.ResourceClaims) == 1 && pod.ResourceClaims[0].ResourceClaimTemplateName == "appearances-gpu"
			if claimed != (test.template != "") {
				t.Errorf("claims = %+v, want the appearances template: %v", pod.ResourceClaims, test.template != "")
			}
		})
	}
}
