package main

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/astrophotography-operator/astrophotography"
	"github.com/liken-sh/liken/astrophotography-operator/solver"
	"github.com/liken-sh/liken/kubernetes/conditions"
)

func TestASolverGetsItsDeploymentAndService(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorkloads(t, nil)
		w.api.put(solversPath, solverObject("lab", nil))
		settle()
		d, found := objectOf[deployment](t, w.api, deploymentsPath, "observatory", "lab-solver")
		if !found {
			t.Fatal("no Deployment lab-solver")
		}
		pod := d.Spec.Template.Spec
		sidecar := pod.InitContainers[0]
		cases := []struct {
			name      string
			got, want any
		}{
			{"strategy", d.Spec.Strategy.Type, "Recreate"},
			{"replicas", *d.Spec.Replicas, int32(1)},
			{"image", pod.Containers[0].Image, testImages.frames},
			{"args", strings.Join(pod.Containers[0].Args, " "), "solver --plate-solver /run/plate-solver/plate-solver.sock"},
			{"sidecar", sidecar.Name + " " + sidecar.RestartPolicy, "plate-solver Always"},
			{"sidecar image", sidecar.Image, testImages.plateSolver},
			{"sidecar args", strings.Join(sidecar.Args, " "), "--socket /run/plate-solver/plate-solver.sock --catalog /catalog/catalog.bin"},
			{"sidecar catalog", sidecar.VolumeMounts[1], volumeMount{Name: "catalog", MountPath: "/catalog", ReadOnly: true}},
			{"catalog", *pod.Volumes[1].Image, imageVolume{Reference: labCatalogImage}},
			{"owner", d.Metadata.OwnerReferences[0].Kind + "/" + d.Metadata.OwnerReferences[0].Name, "Solver/lab"},
			{"pod label", d.Spec.Template.Metadata.Labels[labelManagedBy], managedBy},
		}
		for _, c := range cases {
			if c.got != c.want {
				t.Errorf("%s = %v, want %v", c.name, c.got, c.want)
			}
		}
		if _, held := objectOf[service](t, w.api, servicesPath, "observatory", "lab-solver"); !held {
			t.Error("no Service lab-solver")
		}
	})
}

// Ready goes from no pod, to a pod whose catalog can't be pulled, to a
// ready pod whose catalog the operator reads. Each change of the reason
// posts one Event, and only the failed pull posts a Warning.
func TestReadyFollowsTheSolversPod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorkloads(t, nil)
		w.api.put(solversPath, solverObject("lab", nil))
		settle()
		waiting := readyOf(w.solver(t, "lab"))
		w.api.put(podsPath, stuckSolverPod(map[string]any{"state": waitingState("ErrImagePull", "pull of "+labCatalogImage+" failed")}))
		settle()
		missing := w.solver(t, "lab")
		w.readySolverPod("lab-solver-0", "pod-0")
		settle()
		lab := w.solver(t, "lab")
		cases := []struct {
			name           string
			got            conditions.Condition
			status, reason string
		}{
			{"no pod", waiting, "False", astrophotography.ReasonPodNotReady},
			{"no catalog", readyOf(missing), "False", astrophotography.ReasonCatalogPullFailed},
			{"loaded", readyOf(lab), "True", astrophotography.ReasonLoaded},
		}
		for _, c := range cases {
			if string(c.got.Status) != c.status || c.got.Reason != c.reason {
				t.Errorf("%s: Ready %s %s (%s), want %s %s", c.name, c.got.Status, c.got.Reason, c.got.Message, c.status, c.reason)
			}
		}
		if missing.Status.Endpoint != nil || missing.Status.Catalog != nil {
			t.Errorf("status = %+v before the pod is ready, want no endpoint and no catalog", missing.Status)
		}
		if lab.Status.Endpoint == nil || lab.Status.Endpoint.Host != "lab-solver.observatory.svc" || lab.Status.Catalog == nil || *lab.Status.Catalog != labCatalog {
			t.Errorf("status = %+v, want the endpoint and the lab's catalog", lab.Status)
		}
		if got, want := readyOf(lab).Message, "The solver has a catalog of Gaia DR4, with 12000 stars to magnitude 16"; got != want {
			t.Errorf("the Ready message is %q, want %q", got, want)
		}
		var posted []string
		for _, e := range w.api.recorded.About("Solver", "lab") {
			posted = append(posted, fmt.Sprintf("%s %s %d", e.Type, e.Reason, e.Count))
		}
		want := []string{"Normal PodNotReady 1", "Warning CatalogPullFailed 1", "Normal PodNotReady 1", "Normal Loaded 1"}
		if !slices.Equal(posted, want) {
			t.Errorf("Events %q, want %q", posted, want)
		}
	})
}

// waitingState and endedState are the states of a container, as the
// kubelet writes them.
func waitingState(reason, message string) map[string]any {
	return map[string]any{"waiting": map[string]any{"reason": reason, "message": message}}
}

func endedState(reason, message string) map[string]any {
	return map[string]any{"terminated": map[string]any{"exitCode": 1, "reason": reason, "message": message}}
}

// stuckSolverPod is the pod of the Solver lab, which isn't ready, with a
// status of its container plate-solver.
func stuckSolverPod(status map[string]any) map[string]any {
	pod := podFixture("lab-solver-0", "pod-0", workloadLabels(roleSolver, "lab"), false, "")
	container := map[string]any{"name": plateSolverName}
	for key, value := range status {
		container[key] = value
	}
	pod["status"].(map[string]any)["initContainerStatuses"] = []any{container}
	return pod
}

// A Solver that can't become ready says what a person has to change. The
// messages of the kubelet are those of Kubernetes 1.37.
func TestReadySaysWhatIsWrongWithThePod(t *testing.T) {
	unscheduled := podFixture("lab-solver-0", "pod-0", workloadLabels(roleSolver, "lab"), false, "0/1 nodes are available: 1 Insufficient memory.")
	cases := []struct {
		name    string
		pod     map[string]any
		reason  string
		message string
	}{
		{"a pod that no node fits", unscheduled, astrophotography.ReasonPodNotReady, "Insufficient memory"},
		{"a pod that starts", podFixture("lab-solver-0", "pod-0", workloadLabels(roleSolver, "lab"), false, ""),
			astrophotography.ReasonPodNotReady, "is not ready"},
		{"a catalog that the node waits to pull again",
			stuckSolverPod(map[string]any{"state": waitingState("ImagePullBackOff", `Back-off pulling image "`+labCatalogImage+`"`)}),
			astrophotography.ReasonCatalogPullFailed, "The node can't pull the catalog's image " + labCatalogImage},
		{"a plate-solver that the node can't pull",
			stuckSolverPod(map[string]any{"state": waitingState("ErrImagePull", "failed to pull "+testImages.plateSolver)}),
			astrophotography.ReasonPodNotReady, "The node can't pull the image of plate-solver"},
		{"a kubelet that has no image volumes, which it says only in an Event of the pod",
			stuckSolverPod(map[string]any{"state": waitingState("PodInitializing", "")}),
			astrophotography.ReasonPodNotReady, "The solver's pod lab-solver-0 is not ready. When it stays like this, the Events of the pod say why"},
		{"a container runtime that has no image volumes",
			stuckSolverPod(map[string]any{"state": waitingState("CreateContainerError", "mount failed")}),
			astrophotography.ReasonCatalogNotMounted, "can't mount the catalog's image"},
		{"a catalog that does not open",
			stuckSolverPod(map[string]any{
				"state":     waitingState("CrashLoopBackOff", "back-off 10s restarting failed container"),
				"lastState": endedState("Error", "opening the catalog /catalog/catalog.bin: No such file or directory"),
			}),
			astrophotography.ReasonCatalogNotOpened, "No such file or directory"},
		{"a plate-solver that just ended",
			stuckSolverPod(map[string]any{"state": endedState("OOMKilled", "")}),
			astrophotography.ReasonPodNotReady, "plate-solver ended with the reason OOMKilled"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startWorkloads(t, nil)
				w.api.put(solversPath, solverObject("lab", nil))
				w.api.put(podsPath, c.pod)
				settle()
				ready := readyOf(w.solver(t, "lab"))
				if ready.Status != conditions.False || ready.Reason != c.reason || !strings.Contains(ready.Message, c.message) {
					t.Errorf("Ready is %s %s (%s), want False %s with %q", ready.Status, ready.Reason, ready.Message, c.reason, c.message)
				}
			})
		})
	}
}

// The error of a volume with no type is what remains of an image volume
// when the API server's feature gate is off.
func TestReadySaysWhyTheDeploymentIsRefused(t *testing.T) {
	cases := []struct {
		name, failure, reason string
	}{
		{"an API server that has no image volumes", "spec.template.spec.volumes[1]: Required value: must specify a volume type", astrophotography.ReasonCatalogNotMounted},
		{"another refusal", "exceeded quota", astrophotography.ReasonPodNotReady},
	}
	for _, c := range cases {
		got, bad := solverReport{image: labCatalogImage, failure: fmt.Errorf("%s", c.failure)}.ready()
		if got.Reason != c.reason || !strings.Contains(got.Message, c.failure) || bad != conditions.False {
			t.Errorf("%s: Ready is %s (%s), want %s with the error", c.name, got.Reason, got.Message, c.reason)
		}
	}
}

func TestTheReadyMessageOfACatalogOfAnUnknownRelease(t *testing.T) {
	want := "a catalog of an unknown release of Gaia, with 5 stars to magnitude 12.5"
	if got := catalogText(solver.Catalog{LimitingMagnitude: 12.5, Stars: 5}); got != want {
		t.Errorf("the catalog is %q, want %q", got, want)
	}
}

// The API server keeps a Solver that an older operator created, and it
// has no spec.catalog. The older operator's pod is of no use to this one.
func TestASolverWithoutACatalogSaysSoAndHasNoPod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorkloads(t, nil)
		w.api.put(solversPath, solverObject("lab", nil))
		w.readySolverPod("lab-solver-0", "pod-0")
		settle()
		w.api.put(solversPath, solverObject("lab", map[string]any{"catalog": nil}))
		settle()
		lab := w.solver(t, "lab")
		ready := readyOf(lab)
		if ready.Reason != astrophotography.ReasonNoCatalog || !strings.Contains(ready.Message, "spec.catalog.image is not set") || lab.Status.Endpoint != nil {
			t.Errorf("Ready is %s (%s) with the endpoint %v, want NoCatalog and no endpoint", ready.Reason, ready.Message, lab.Status.Endpoint)
		}
		if _, held := objectOf[deployment](t, w.api, deploymentsPath, "observatory", "lab-solver"); held {
			t.Error("the Deployment still exists, want it deleted")
		}
	})
}

// A new pod gets its own request, sent to the pod's IP address.
func TestTheCatalogIsReadOnceFromEachPod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorkloads(t, nil)
		w.api.put(solversPath, solverObject("lab", nil))
		w.readySolverPod("lab-solver-0", "pod-0")
		settle()
		w.api.put(targetsPath, object("observatory", "m42", nil, map[string]any{}))
		settle()
		w.api.remove(podsPath, "observatory", "lab-solver-0")
		fainter := solver.Catalog{Release: "DR4", LimitingMagnitude: 18, Stars: 90000}
		w.peers.set(func(f *fakePeers) { f.catalog = fainter })
		w.readySolverPod("lab-solver-1", "pod-1")
		settle()
		first, second := w.peers.count("GET 10.42.0.10:8080/catalog"), w.peers.count("GET 10.42.0.11:8080/catalog")
		if first != 1 || second != 1 {
			t.Errorf("the catalog was read %d times from the first pod and %d from the second, want 1 and 1", first, second)
		}
		if got := w.solver(t, "lab").Status.Catalog; got == nil || *got != fainter {
			t.Errorf("catalog %+v, want the new pod's", got)
		}
	})
}

// A failed request for the catalog is sent again after retryAfter, with
// no change in the cluster to wake the loop.
func TestACatalogThatFailsIsReadAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorkloads(t, nil)
		w.peers.set(func(f *fakePeers) { f.failures[solver.PathCatalog] = repeated(http.StatusServiceUnavailable, 1) })
		w.api.put(solversPath, solverObject("lab", nil))
		w.readySolverPod("lab-solver-0", "pod-0")
		settle()
		failing := readyOf(w.solver(t, "lab"))
		time.Sleep(retryAfter)
		synctest.Wait()
		if failing.Reason != astrophotography.ReasonPodNotReady || readyOf(w.solver(t, "lab")).Reason != astrophotography.ReasonLoaded {
			t.Errorf("Ready was %s (%s) and then %s, want PodNotReady and then Loaded",
				failing.Reason, failing.Message, readyOf(w.solver(t, "lab")).Reason)
		}
	})
}

func TestADeletedPodIsNotRequestedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorkloads(t, nil)
		w.peers.set(func(f *fakePeers) { f.failures[solver.PathCatalog] = repeated(http.StatusServiceUnavailable, 100) })
		w.api.put(solversPath, solverObject("lab", nil))
		w.readySolverPod("lab-solver-0", "pod-0")
		settle()
		w.api.remove(podsPath, "observatory", "lab-solver-0")
		settle()
		time.Sleep(2 * retryAfter)
		synctest.Wait()
		if got := w.peers.count("GET 10.42.0.10:8080/catalog"); got != 1 {
			t.Errorf("the deleted pod received %d requests, want one", got)
		}
	})
}

// An edit of the spec changes the pod template, so the operator
// replaces the Deployment.
func TestAnotherCatalogReplacesTheDeployment(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorkloads(t, nil)
		w.api.put(solversPath, solverObject("lab", nil))
		settle()
		w.api.put(solversPath, solverObject("lab", map[string]any{"catalog": map[string]any{"image": "registry.lab/full:1"}}))
		settle()
		d, _ := objectOf[deployment](t, w.api, deploymentsPath, "observatory", "lab-solver")
		if image := d.Spec.Template.Spec.Volumes[1].Image.Reference; image != "registry.lab/full:1" {
			t.Errorf("the Deployment mounts %s, want registry.lab/full:1", image)
		}
		if writes := w.api.writes(deploymentsPath); len(writes) != 2 {
			t.Errorf("writes %q, want a create and a replace", writes)
		}
	})
}

// withoutImages makes an operator whose image is named by a digest alone, so it
// can't name the image of its pods.
func withoutImages(o *operator) {
	o.images = podImages{}
	_, o.imagesFault = framesImage("ghcr.io/liken-sh/astrophotography-operator@sha256:c0ffee")
}

func TestASolverIsNotReadyWithoutTheImagesOfItsPod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorkloads(t, withoutImages)
		w.api.put(solversPath, solverObject("lab", nil))
		settle()
		ready := readyOf(w.solver(t, "lab"))
		if ready.Reason != astrophotography.ReasonPodNotReady || !strings.Contains(ready.Message, framesImageVariable) {
			t.Errorf("Ready reason is %s (%s), want PodNotReady and the variable to set", ready.Reason, ready.Message)
		}
		if _, held := objectOf[deployment](t, w.api, deploymentsPath, "observatory", "lab-solver"); held {
			t.Error("a Deployment with no image")
		}
	})
}

// A pass that finds nothing new writes nothing, so a status write does
// not cause another pass that writes again.
func TestASettledSolverIsNotWrittenAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorkloads(t, nil)
		w.api.put(solversPath, solverObject("lab", nil))
		w.readySolverPod("lab-solver-0", "pod-0")
		settle()
		before := len(w.api.writes(solversPath))
		w.api.put(targetsPath, object("observatory", "m42", nil, map[string]any{}))
		settle()
		if after := len(w.api.writes(solversPath)); after != before {
			t.Errorf("%d status writes after a change elsewhere, want none", after-before)
		}
	})
}
