package main

import (
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	drav1 "k8s.io/kubelet/pkg/apis/dra/v1"
)

// claimedBy returns a container that names a claim of its pod, or one request
// of the claim.
func claimedBy(name string, claims ...corev1.ResourceClaim) corev1.Container {
	return corev1.Container{Name: name, Resources: corev1.ResourceRequirements{Claims: claims}}
}

// runOwn stores somebody's own pod with the claim duet, as the kubelet reports it.
func (w *world) runOwn(containers ...corev1.Container) {
	claim := "duet"
	pod := corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "duet", Namespace: "studio"},
		Spec: corev1.PodSpec{NodeName: stage, Containers: containers, ResourceClaims: []corev1.PodResourceClaim{
			{Name: "midi", ResourceClaimTemplateName: &claim},
		}},
		Status: corev1.PodStatus{Phase: corev1.PodRunning, ResourceClaimStatuses: []corev1.PodResourceClaimStatus{{Name: "midi", ResourceClaimName: &claim}}},
	}
	for _, each := range containers {
		pod.Status.ContainerStatuses = append(pod.Status.ContainerStatuses, corev1.ContainerStatus{
			Name: each.Name, State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
		})
	}
	w.api.put(podsIn, "duet", pod)
	settle()
}

// setContainer changes what the kubelet says of a container of that pod, now
// and before.
func (w *world) setContainer(t *testing.T, container string, restarts int32, now, before corev1.ContainerState) {
	t.Helper()
	status := stored[corev1.Pod](t, w.api, podsIn, "duet").Status
	for i := range status.ContainerStatuses {
		if each := &status.ContainerStatuses[i]; each.Name == container {
			each.RestartCount, each.State, each.LastTerminationState = restarts, now, before
		}
	}
	w.edit(podsIn, "duet", func(object map[string]any) { object["status"] = clone(status) })
	settle()
}

// crash ends a container, and starts it again a second later.
func (w *world) crash(t *testing.T, container string) {
	t.Helper()
	w.setContainer(t, container, 0, crashed, corev1.ContainerState{})
	time.Sleep(time.Second)
	w.setContainer(t, container, 1, corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}, crashed)
	time.Sleep(time.Second)
}

// The claim stays when a container ends, so the router sees nothing.
func TestTheNotesOfAProgramThatCrashedEnd(t *testing.T) {
	midi := corev1.ResourceClaim{Name: "midi"}
	silence := []string{"silence 24:0"}
	cases := []struct {
		name       string
		containers []corev1.Container
		crashed    string
		want       []string
	}{
		{"it's the only container", []corev1.Container{claimedBy("play", midi)}, "play", silence},
		{"it names the request", []corev1.Container{claimedBy("play", corev1.ResourceClaim{Name: "midi", Request: "to"})}, "play", silence},
		{"it has a neighbor", []corev1.Container{claimedBy("play", midi), claimedBy("web")}, "play", silence},
		{"the neighbor crashed", []corev1.Container{claimedBy("play", midi), claimedBy("web")}, "web", nil},
		{"the neighbor has another claim", []corev1.Container{claimedBy("play", midi), claimedBy("web", corev1.ResourceClaim{Name: "gpu"})}, "web", nil},
		{"the neighbor has another request", []corev1.Container{
			claimedBy("play", corev1.ResourceClaim{Name: "midi", Request: "to"}), claimedBy("web", corev1.ResourceClaim{Name: "midi", Request: "screen"}),
		}, "web", nil},
		{"the neighbor has another request, and the program crashed", []corev1.Container{
			claimedBy("play", corev1.ResourceClaim{Name: "midi", Request: "to"}), claimedBy("web", corev1.ResourceClaim{Name: "midi", Request: "screen"}),
		}, "play", silence},
		{"two containers can play", []corev1.Container{claimedBy("play", midi), claimedBy("web", midi)}, "web", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := claiming(t)
				w.mustPrepare(t, w.allocate("duet", "to="+synthDevice))
				w.runOwn(c.containers...)
				w.router.take()
				w.crash(t, c.crashed)
				w.expectDone(t, c.want...)
			})
		})
	}
}

// The operator was away while the program crashed, and starts twice after that.
func TestACrashDuringARestartIsSilencedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.router.addCables(t, 5, 4)
		stop := w.startNode(t, stage, w.router)
		w.mustPrepare(t, w.allocate("duet", "to="+synthDevice))
		w.runOwn(claimedBy("play", corev1.ResourceClaim{Name: "midi"}))
		stop()
		w.router.take()
		w.crash(t, "play")
		w.startNode(t, stage, w.router)()
		w.startNode(t, stage, w.router)
		w.expectDone(t, "silence 24:0")
	})
}

// An earlier release wrote no count to the file, and the program restarted long
// ago.
func TestAnUpgradeSilencesNoProgram(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := claiming(t)
		w.runOwn(claimedBy("play", corev1.ResourceClaim{Name: "midi"}))
		w.crash(t, "play")
		w.router.take()
		w.mustPrepare(t, w.allocate("duet", "to="+synthDevice))
		time.Sleep(time.Minute)
		w.expectDone(t, "connect 36:0 24:0")
	})
}

// The kubelet can wait for something else than the time after a crash before it
// starts the container again. It raises its count only at that start.
func TestACrashIsSilencedOnceWhateverTheKubeletWaitsFor(t *testing.T) {
	for _, reason := range []string{"CrashLoopBackOff", "ErrImagePull", "ImagePullBackOff", "CreateContainerConfigError"} {
		t.Run(reason, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := claiming(t)
				w.mustPrepare(t, w.allocate("duet", "to="+synthDevice))
				w.runOwn(claimedBy("play", corev1.ResourceClaim{Name: "midi"}))
				w.router.take()
				w.setContainer(t, "play", 0, crashed, corev1.ContainerState{})
				w.setContainer(t, "play", 0, corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: reason}}, crashed)
				w.setContainer(t, "play", 1, corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}, crashed)
				w.expectDone(t, "silence 24:0")
			})
		})
	}
}

// An init container ends before the others start, and a sidecar runs beside
// them.
func TestAnInitContainerThatIsDoneCannotPlay(t *testing.T) {
	always, never := corev1.ContainerRestartPolicyAlways, corev1.ContainerRestartPolicyNever
	done := corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{}}
	silence := []string{"silence 24:0"}
	cases := []struct {
		name   string
		policy *corev1.ContainerRestartPolicy
		state  corev1.ContainerState
		want   []string
	}{
		{"it's done", nil, done, silence},
		{"it's done, and has a policy of its own", &never, done, silence},
		{"it failed", nil, crashed, nil},
		{"it's a sidecar", &always, corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}, nil},
		{"it's a sidecar that ended", &always, done, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := claiming(t)
				w.mustPrepare(t, w.allocate("duet", "to="+synthDevice))
				midi := corev1.ResourceClaim{Name: "midi"}
				w.runOwn(claimedBy("play", midi))
				setup := claimedBy("setup", midi)
				setup.RestartPolicy = c.policy
				w.edit(podsIn, "duet", func(object map[string]any) {
					object["spec"].(map[string]any)["initContainers"] = []any{clone(setup)}
					object["status"].(map[string]any)["initContainerStatuses"] = []any{clone(corev1.ContainerStatus{Name: "setup", State: c.state})}
				})
				settle()
				w.router.take()
				w.crash(t, "play")
				w.expectDone(t, c.want...)
			})
		})
	}
}

// Nothing else in the pod has the claim, so the note is from the init container.
func TestTheNotesOfTheOnlyInitContainerEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := claiming(t)
		w.mustPrepare(t, w.allocate("duet", "to="+synthDevice))
		w.runOwn(claimedBy("web"))
		setInit := func(state corev1.ContainerState) {
			w.edit(podsIn, "duet", func(object map[string]any) {
				object["spec"].(map[string]any)["initContainers"] = []any{clone(claimedBy("setup", corev1.ResourceClaim{Name: "midi"}))}
				object["status"].(map[string]any)["initContainerStatuses"] = []any{clone(corev1.ContainerStatus{Name: "setup", State: state})}
			})
			settle()
		}
		setInit(corev1.ContainerState{Running: &corev1.ContainerStateRunning{}})
		w.router.take()
		setInit(corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{}})
		w.expectDone(t, "silence 24:0")
	})
}

// The driver reads the answer after the lock is gone, while a pass counts an
// end.
func TestAnAnswerToTheKubeletDoesNotChange(t *testing.T) {
	cases := []struct {
		name string
		run  func(*testing.T) (*world, *drav1.Claim)
		end  func(*testing.T, *world)
	}{
		{"somebody's own pod", func(t *testing.T) (*world, *drav1.Claim) {
			w := claiming(t)
			claim := w.allocate("duet", "to="+synthDevice)
			w.mustPrepare(t, claim)
			w.runOwn(claimedBy("play", corev1.ResourceClaim{Name: "midi"}))
			return w, claim
		}, func(t *testing.T, w *world) { w.crash(t, "play") }},
		{"a Sequencer", drumming, func(_ *testing.T, w *world) { w.setRestarts(1) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w, claim := c.run(t)
				asked, err := w.driver.allocated(claim)
				must(t, err)
				answer, err := w.driver.node.prepare(t.Context(), claim, asked)
				must(t, err)
				before := slices.Clone(answer)
				c.end(t, w)
				if !reflect.DeepEqual(answer, before) {
					t.Errorf("the answer is %+v, want %+v", answer, before)
				}
			})
		})
		// The kubelet asks again while the pass runs. Only the race detector
		// sees a fault here.
		t.Run(c.name+", at the same time", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w, claim := c.run(t)
				go func() {
					for range 100 {
						w.driver.NodePrepareResources(t.Context(), &drav1.NodePrepareResourcesRequest{Claims: []*drav1.Claim{claim}})
					}
				}()
				c.end(t, w)
			})
		})
	}
}
