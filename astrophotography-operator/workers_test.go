package main

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"
)

// reservationObject builds a Reservation held by this operator, in the
// given phase, whose session records the outbox claim if outbox is not
// empty.
func reservationObject(name, phase, outbox string) map[string]any {
	o := object("observatory", name, nil, map[string]any{"telescope": "east", "holder": managedBy})
	status := map[string]any{"phase": phase}
	if outbox != "" {
		status["session"] = map[string]any{"outbox": map[string]any{"claimName": outbox}}
	}
	o["status"] = status
	return o
}

func TestAReservationGetsItsWorker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorkloads(t, nil)
		w.api.put(reservationsPath, reservationObject("tonight", "Ready", "frames"))
		settle()
		d, found := objectOf[deployment](t, w.api, deploymentsPath, "observatory", "tonight-astrophotography")
		if !found {
			t.Fatal("the Deployment tonight-astrophotography does not exist")
		}
		pod := d.Spec.Template.Spec
		sidecar := pod.InitContainers[0]
		cases := []struct {
			name      string
			got, want any
		}{
			{"image", pod.Containers[0].Image, testImages.operator},
			{"args", strings.Join(pod.Containers[0].Args, " "), "worker --plate-solver /run/plate-solver/plate-solver.sock"},
			{"sidecar", sidecar.Name + " " + sidecar.RestartPolicy, "plate-solver Always"},
			{"sidecar image", sidecar.Image, testImages.plateSolver},
			// plate-solver's README says that every frame fits in 512Mi.
			{"sidecar memory", sidecar.Resources.Limits["memory"], "512Mi"},
			// The status of the container then has the end of its log.
			{"sidecar termination message", sidecar.TerminationMessagePolicy, "FallbackToLogsOnError"},
			// Opening a catalog of gigabytes on a slow disk takes seconds.
			{"sidecar seconds to start", sidecar.StartupProbe.PeriodSeconds * sidecar.StartupProbe.FailureThreshold, int32(30)},
			{"sidecar args", strings.Join(sidecar.Args, " "), "--socket /run/plate-solver/plate-solver.sock --frames /outbox"},
			{"sidecar outbox", sidecar.VolumeMounts[1], volumeMount{Name: "outbox", MountPath: "/outbox", ReadOnly: true}},
			{"outbox", pod.Volumes[0].PersistentVolumeClaim.ClaimName, "frames"},
			{"mount", pod.Containers[0].VolumeMounts[0].MountPath, "/outbox"},
			{"group", pod.SecurityContext.FSGroup, int64(1000)},
			{"owner", d.Metadata.OwnerReferences[0].Kind + "/" + d.Metadata.OwnerReferences[0].Name, "Reservation/tonight"},
		}
		for _, c := range cases {
			if c.got != c.want {
				t.Errorf("%s = %v, want %v", c.name, c.got, c.want)
			}
		}
		// The runner reaches the worker also while plate-solver restarts.
		if s, _ := objectOf[service](t, w.api, servicesPath, "observatory", "tonight-astrophotography"); !s.Spec.PublishNotReadyAddresses {
			t.Error("the Service tonight-astrophotography does not exist, or leaves out a pod that is not ready")
		}
	})
}

func TestAWorkerRunsWhileItsReservationIsActive(t *testing.T) {
	cases := []struct {
		name, phase, outbox string
		runs                bool
	}{
		{"activating", "Activating", "frames", true},
		{"ready", "Ready", "frames", true},
		{"ready with no outbox", "Ready", "", false},
		{"scheduled", "Scheduled", "frames", false},
		{"deactivating", "Deactivating", "frames", false},
		{"released", "Released", "frames", false},
		{"failed", "Failed", "frames", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startWorkloads(t, nil)
				w.api.put(reservationsPath, reservationObject("tonight", "Ready", "frames"))
				settle()
				w.api.put(reservationsPath, reservationObject("tonight", c.phase, c.outbox))
				settle()
				_, deployed := objectOf[deployment](t, w.api, deploymentsPath, "observatory", "tonight-astrophotography")
				_, served := objectOf[service](t, w.api, servicesPath, "observatory", "tonight-astrophotography")
				if deployed != c.runs || served != c.runs {
					t.Errorf("Deployment exists = %v and Service exists = %v, want both %v", deployed, served, c.runs)
				}
			})
		})
	}
}

func TestAWorkerIsDeletedWithItsReservation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorkloads(t, nil)
		w.api.put(reservationsPath, reservationObject("tonight", "Ready", "frames"))
		settle()
		w.api.remove(reservationsPath, "observatory", "tonight")
		settle()
		if _, held := objectOf[deployment](t, w.api, deploymentsPath, "observatory", "tonight-astrophotography"); held {
			t.Error("the worker Deployment still exists, want it deleted")
		}
	})
}

func TestAWorkerPodThatCannotBeScheduledWarnsOncePerMessage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorkloads(t, nil)
		w.api.put(reservationsPath, reservationObject("tonight", "Ready", "frames"))
		labels := workloadLabels(roleWorker, "tonight")
		waiting := "0/1 nodes are available: 1 node has pod using PersistentVolumeClaim with the same name and ReadWriteOncePod access mode."
		w.api.put(podsPath, podFixture("tonight-astrophotography-0", "worker-0", labels, false, waiting))
		settle()
		w.api.put(targetsPath, object("observatory", "m42", nil, map[string]any{}))
		settle()
		w.api.put(podsPath, podFixture("tonight-astrophotography-0", "worker-0", labels, false, "0/1 nodes are available: 1 Insufficient cpu."))
		settle()
		w.api.put(podsPath, podFixture("tonight-astrophotography-0", "worker-0", labels, true, ""))
		settle()
		var messages []string
		for _, e := range w.api.recorded.About("Reservation", "tonight") {
			messages = append(messages, e.Type+" "+e.Reason+": "+e.Message)
		}
		want := []string{
			"Warning AstrophotographyWorkerPending: The worker pod tonight-astrophotography-0 cannot start: " + waiting,
			"Warning AstrophotographyWorkerPending: The worker pod tonight-astrophotography-0 cannot start: 0/1 nodes are available: 1 Insufficient cpu.",
		}
		if strings.Join(messages, "\n") != strings.Join(want, "\n") {
			t.Errorf("Events\n%s\nwant\n%s", strings.Join(messages, "\n"), strings.Join(want, "\n"))
		}
	})
}

// The kubelet changes between two reasons while it pulls an image again
// and again. Each of them gets one Event and one line in the log.
func TestAWorkerPodThatCannotPullItsImageWarnsOncePerMessage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorkloads(t, nil)
		w.api.put(reservationsPath, reservationObject("tonight", "Ready", "frames"))
		for range 3 {
			w.api.put(podsPath, stuckWorkerPod("tonight", "ErrImagePull", "plate-solver:tset: not found"))
			settle()
			w.api.put(podsPath, stuckWorkerPod("tonight", "ImagePullBackOff", pullError))
			settle()
		}
		var messages []string
		for _, e := range w.api.recorded.About("Reservation", "tonight") {
			messages = append(messages, e.Type+" "+e.Reason+": "+e.Message)
		}
		start := "Warning AstrophotographyWorkerPending: The worker pod tonight-astrophotography-0 cannot start: the container plate-solver waits with the reason "
		want := []string{start + "ErrImagePull: plate-solver:tset: not found", start + "ImagePullBackOff: " + pullError}
		if !slices.Equal(messages, want) {
			t.Errorf("Events\n%s\nwant\n%s", strings.Join(messages, "\n"), strings.Join(want, "\n"))
		}
		if got := strings.Count(w.logs.String(), pullError); got != 1 {
			t.Errorf("the log has the error %d times, want once", got)
		}
	})
}

// A Service name is a DNS label of at most 63 characters, so a
// Reservation whose name is too long for <name>-astrophotography gets
// no worker, and the operator logs why.
func TestAReservationWithALongNameGetsNoWorker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorkloads(t, nil)
		name := strings.Repeat("a", 48)
		w.api.put(reservationsPath, reservationObject(name, "Ready", "frames"))
		settle()
		if writes := w.api.writes(deploymentsPath); len(writes) != 0 || !strings.Contains(w.logs.String(), workerName(name)) {
			t.Errorf("writes %q, want none, and the log %q, want the Service name %s", writes, w.logs.String(), workerName(name))
		}
	})
}

func TestNoWorkerIsCreatedWithoutAnImage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorkloads(t, func(o *operator) { o.images = podImages{} })
		w.api.put(reservationsPath, reservationObject("tonight", "Ready", "frames"))
		settle()
		if writes := w.api.writes(deploymentsPath); len(writes) != 0 || !strings.Contains(w.logs.String(), errNoImages.Error()) {
			t.Errorf("writes %q, want none, and the log %q, want %q", writes, w.logs.String(), errNoImages.Error())
		}
	})
}
