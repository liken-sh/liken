package main

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

const (
	recorderName    = "practice"
	practiceKey     = namespace + "/" + recorderName
	screenKey       = practiceKey + "-screen"
	practiceUID     = "0c1f1c50-6a5c-4f38-8a35-2f0c9e5b7a11"
	screenTemplate  = "practice-screen"
	screenPodSuffix = "-6c9f7d5b8-x2x4k"
)

// practice returns a Recorder of the Studio practice-room, with the
// defaults that the API server fills in.
func practice(changes ...func(*recording.Recorder)) recording.Recorder {
	r := recording.Recorder{
		Metadata: recording.Metadata{Name: recorderName, Namespace: namespace, UID: practiceUID},
		Spec: recording.RecorderSpec{
			Studio: studioName, TimeZone: "America/New_York", MaxDuration: "12h",
			Channels: recording.Channels{Include: []string{"drums", "vocal"}, Exclude: []string{"snare"}},
			Outbox:   recording.Volume{ClaimName: outboxClaim},
			Archive:  recording.Volume{ClaimName: "recordings"},
			Screen:   &recording.Screen{ResourceClaimTemplateName: screenTemplate, DarkAfter: "10m"},
		},
	}
	for _, change := range changes {
		change(&r)
	}
	return r
}

// offerScreen creates the Recorder, and runs the operator.
func (w *world) offerScreen(t *testing.T, changes ...func(*recording.Recorder)) {
	t.Helper()
	w.api.put(recordersKind, practice(changes...))
	w.run(t)
}

// startScreenPod creates the pod that the Deployment controller would.
func (w *world) startScreenPod(t *testing.T, suffix string, status object) {
	t.Helper()
	template := stored[deployment](t, w.api, deploymentsKind, screenKey).Spec.Template
	w.api.put(podsKind, object{
		"metadata": object{"name": recorderName + "-screen" + suffix, "namespace": namespace, "labels": template.Labels},
		"spec":     clone(template.Spec), "status": status,
	})
	w.wait(second)
}

func (w *world) recorder(t *testing.T) recording.Recorder {
	t.Helper()
	return stored[recording.Recorder](t, w.api, recordersKind, practiceKey)
}

func expectScreen(t *testing.T, r recording.Recorder, status conditions.Status, reason string, words ...string) {
	t.Helper()
	expect(t, recording.Recording{Status: recording.Status{Conditions: r.Status.Conditions}}, conditionScreenReady, status, reason, words...)
}

var screenObjects = []string{accountsKind, roleBindingsKind, deploymentsKind}

func TestAScreenGetsItsDeploymentAndItsAccess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.offerScreen(t)
		for _, resource := range screenObjects {
			held := stored[metav1.PartialObjectMetadata](t, w.api, resource, screenKey)
			if len(held.OwnerReferences) != 1 || held.OwnerReferences[0].UID != practiceUID || held.OwnerReferences[0].Kind != recording.RecorderKind {
				t.Errorf("the owners of the object in %s are %+v, want the Recorder", resource, held.OwnerReferences)
			}
		}
		binding := stored[roleBinding](t, w.api, roleBindingsKind, screenKey)
		if binding.RoleRef.Kind != "ClusterRole" || binding.RoleRef.Name != controlRole || len(binding.Subjects) != 1 || binding.Subjects[0].Name != recorderName+"-screen" || binding.Subjects[0].Namespace != namespace {
			t.Errorf("the RoleBinding is %+v for %+v, want %s for the screen's account", binding.RoleRef, binding.Subjects, controlRole)
		}
		expectScreen(t, w.recorder(t), conditions.False, reasonScreenStarting)
		w.wait(time.Hour)
		if got := w.api.count("create "); got != len(screenObjects) {
			t.Errorf("the operator sent %d creates, want one for each object", got)
		}
	})
}

// The two containers share one claim, and only control can use the API
// server.
func TestTheScreensPodSplitsTheHardwareAndTheAccess(t *testing.T) {
	template := newScreenDeployment(new(practice()), testImages).Spec.Template.Spec
	cases := []struct {
		container, image string
		requests         []string
		access           bool
	}{
		{controlContainer, testOwnImage, []string{"keyboard"}, true},
		{screenContainer, testScreenImage, []string{"display", "render"}, false},
	}
	for index, c := range cases {
		t.Run(c.container, func(t *testing.T) {
			got := template.Containers[index]
			if got.Name != c.container || got.Image != c.image {
				t.Errorf("the container is %s with %s, want %s with %s", got.Name, got.Image, c.container, c.image)
			}
			var requests []string
			for _, claim := range got.Resources.Claims {
				requests = append(requests, claim.Request)
			}
			if !slices.Equal(requests, c.requests) {
				t.Errorf("the container's part of the claim is %q, want %q", requests, c.requests)
			}
			if access := len(got.VolumeMounts) > 0; access != c.access {
				t.Errorf("the container has a volume with a token: %v, want %v", access, c.access)
			}
			if held := got.SecurityContext; *held.AllowPrivilegeEscalation || !*held.ReadOnlyRootFilesystem || held.Capabilities.Drop[0] != "ALL" {
				t.Errorf("the security context is %+v, want no privileges", held)
			}
		})
	}
	if *template.AutomountServiceAccountToken {
		t.Error("the kubelet would mount a token into both containers")
	}
	if len(template.ResourceClaims) != 1 || *template.ResourceClaims[0].ResourceClaimTemplateName != screenTemplate {
		t.Errorf("the pod's claims are %+v, want one from %s", template.ResourceClaims, screenTemplate)
	}
}

// The token of the tuner lets its holder hear the room, so only control has
// it. A Recorder without a tuner keeps the pod that it has, because another
// one would restart its screen.
func TestOnlyControlGetsTheAccessOfTheTuner(t *testing.T) {
	plain := newScreenDeployment(new(practice()), testImages)
	tuned := newScreenDeployment(new(practice(tuning)), testImages)
	pod := &tuned.Spec.Template.Spec
	if got := pod.Containers[1].VolumeMounts; len(got) != 0 {
		t.Errorf("the container %s has the volumes %+v, want none", pod.Containers[1].Name, got)
	}
	mounts := pod.Containers[0].VolumeMounts
	if len(mounts) != 2 || len(pod.Volumes) != 2 {
		t.Fatalf("control has the mounts %+v of the volumes %+v, want two", mounts, pod.Volumes)
	}
	if mounts[1].Name != pod.Volumes[1].Name || mounts[1].MountPath != audioAccessDir || !mounts[1].ReadOnly {
		t.Errorf("the mount is %+v, want %s, read-only", mounts[1], audioAccessDir)
	}
	sources := pod.Volumes[1].Projected.Sources
	if token := sources[0].ServiceAccountToken; token.Audience != audioAudience || token.Path != audioTokenFile {
		t.Errorf("the token is %+v, want one for %s", token, audioAudience)
	}
	bundle := sources[1].ClusterTrustBundle
	if *bundle.SignerName != "audio.liken.sh/api" || bundle.LabelSelector.MatchLabels["audio.liken.sh/api-ca"] != "true" || bundle.Path != audioAuthorityFile {
		t.Errorf("the authority is %+v, want the one of audio-api", bundle)
	}
	if bundle.Optional == nil || !*bundle.Optional {
		t.Error("without audio-api, the pod would never start, and the space bar would do nothing")
	}

	if got := pod.Containers[0].Resources.Requests; got.Cpu().String() != tunerCPU || got.Memory().String() != tunerMemory {
		t.Errorf("control requests %v, want %s and %s for the pitch", got, tunerCPU, tunerMemory)
	}

	pod.Volumes, pod.Containers[0].VolumeMounts = pod.Volumes[:1], mounts[:1]
	pod.Containers[0].Resources = plain.Spec.Template.Spec.Containers[0].Resources
	if !reflect.DeepEqual(tuned.Spec, plain.Spec) {
		t.Error("a tuner changes something else of the pod")
	}
	lower := newScreenDeployment(new(practice(func(r *recording.Recorder) { r.Spec.Tuner = &recording.Tuner{ReferenceHertz: 415} })), testImages)
	if lower.Annotations[annotationTemplate] != tuned.Annotations[annotationTemplate] {
		t.Error("another reference pitch restarts the screen")
	}
}

func TestScreenReady(t *testing.T) {
	scheduled := object{"type": "PodScheduled", "status": "True"}
	cases := []struct {
		name   string
		status object
		want   conditions.Status
		reason string
		words  string
	}{
		{"no node has the hardware", object{"phase": "Pending", "conditions": []any{object{"type": "PodScheduled", "status": "False", "message": "0/1 nodes are available: 1 cannot allocate all claims."}}},
			conditions.False, reasonUnschedulable, "cannot allocate all claims"},
		{"no claim yet", object{"phase": "Pending"}, conditions.False, reasonScreenStarting, "ResourceClaimTemplate " + screenTemplate},
		{"starting", object{"phase": "Pending", "conditions": []any{scheduled}}, conditions.False, reasonScreenStarting, "is starting"},
		{"an image that can't be pulled", object{"phase": "Pending", "conditions": []any{scheduled}, "containerStatuses": []any{
			object{"name": controlContainer, "state": object{"running": object{}}},
			object{"name": screenContainer, "state": object{"waiting": object{"reason": "ImagePullBackOff", "message": "Back-off pulling image"}}},
		}}, conditions.False, reasonContainerWaiting, "ImagePullBackOff"},
		{"ready", object{"phase": "Running", "conditions": []any{scheduled, object{"type": "Ready", "status": "True"}}}, conditions.True, reasonScreenReady, screenPodSuffix},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.offerScreen(t)
				w.startScreenPod(t, screenPodSuffix, c.status)
				expectScreen(t, w.recorder(t), c.want, c.reason, c.words)
			})
		})
	}
}

// The Deployment replaces a pod that the kubelet ended, and the old pod
// can stay for a while.
func TestAnEndedPodDoesntDescribeTheScreen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.offerScreen(t)
		w.startScreenPod(t, "-new", object{"phase": "Running", "conditions": []any{object{"type": "Ready", "status": "True"}}})
		w.startScreenPod(t, "-old", object{"phase": "Failed", "reason": "Evicted"})
		expectScreen(t, w.recorder(t), conditions.True, reasonScreenReady)
	})
}

func TestARecorderWithoutAScreen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.offerScreen(t, func(r *recording.Recorder) { r.Spec.Screen = nil })
		expectScreen(t, w.recorder(t), conditions.False, reasonNoScreen)
		if got := w.api.count("create "); got != 0 {
			t.Errorf("the operator sent %d creates, want none", got)
		}
	})
}

func TestTheScreenIsRemovedWithItsField(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.offerScreen(t)
		w.api.edit(recordersKind, practiceKey, func(r object) { delete(r["spec"].(object), "screen") })
		w.wait(second)
		for _, resource := range screenObjects {
			if w.api.exists(resource, screenKey) {
				t.Errorf("the object in %s remains", resource)
			}
		}
		expectScreen(t, w.recorder(t), conditions.False, reasonNoScreen)
	})
}

func TestWhatReplacesTheDeployment(t *testing.T) {
	cases := []struct {
		name   string
		act    func(object)
		writes int
	}{
		{"another claim template", func(r object) {
			r["spec"].(object)["screen"] = object{"resourceClaimTemplateName": "other"}
		}, 1},
		{"another time until the screen goes dark", func(r object) {
			r["spec"].(object)["screen"].(object)["darkAfter"] = "1h"
		}, 0},
		{"a tuner", func(r object) { r["spec"].(object)["tuner"] = object{"referenceHertz": 440} }, 1},
		{"other settings of the sessions", func(r object) { r["spec"].(object)["maxDuration"] = "1h" }, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.offerScreen(t)
				w.api.edit(recordersKind, practiceKey, c.act)
				w.wait(time.Minute)
				if got := w.api.count("replace "); got != c.writes {
					t.Errorf("the operator replaced the Deployment %d times, want %d", got, c.writes)
				}
				wanted := newScreenDeployment(new(w.recorder(t)), testImages).Spec.Template.Spec.ResourceClaims
				got := stored[deployment](t, w.api, deploymentsKind, screenKey).Spec.Template.Spec.ResourceClaims
				if *got[0].ResourceClaimTemplateName != *wanted[0].ResourceClaimTemplateName {
					t.Errorf("the Deployment uses the template %s, want %s", *got[0].ResourceClaimTemplateName, *wanted[0].ResourceClaimTemplateName)
				}
			})
		})
	}
}

// Each of these could be somebody else's, and a RoleBinding for their
// account would give it access that nobody asked for.
func TestAnObjectOfSomebodyElseKeepsItsName(t *testing.T) {
	for _, resource := range screenObjects {
		for _, labels := range []object{nil, {labelManagedBy: componentName}} {
			name := resource
			if labels != nil {
				name += " with the operator's label"
			}
			t.Run(name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					w := newWorld(t)
					w.api.put(resource, object{"metadata": object{"name": recorderName + "-screen", "namespace": namespace, "labels": labels}, "spec": object{}})
					w.offerScreen(t)
					expectScreen(t, w.recorder(t), conditions.False, reasonNameTaken, recorderName+"-screen")
					if got := w.api.count("replace "); got != 0 {
						t.Errorf("the operator sent %d replacements, want none", got)
					}
				})
			})
		}
	}
}

func TestARefusedDeploymentIsReported(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.overQuota[deploymentsKind] = true
		w.offerScreen(t)
		expectScreen(t, w.recorder(t), conditions.False, reasonCreateRefused, "exceeded quota")
		w.api.change(func(a *fakeAPI) { a.overQuota[deploymentsKind] = false })
		w.wait(firstRefusalDelay)
		expectScreen(t, w.recorder(t), conditions.False, reasonScreenStarting)
	})
}

// A quota on pods refuses the Deployment controller, and only the
// Deployment says so.
func TestARefusedPodIsReported(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.offerScreen(t)
		w.api.edit(deploymentsKind, screenKey, func(d object) {
			d["status"] = object{"conditions": []any{object{"type": "ReplicaFailure", "status": "True", "message": "exceeded quota: studio"}}}
		})
		w.wait(second)
		expectScreen(t, w.recorder(t), conditions.False, reasonCreateRefused, "exceeded quota")
	})
}

func TestAnUnknownScreenImageStopsOnlyTheScreen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.images = images{own: testOwnImage, recorder: testImage, screenProblem: errors.New("set " + screenImageVariable)}
		w.api.put(recordersKind, practice())
		w.record(t)
		expectScreen(t, w.recorder(t), conditions.False, reasonScreenImageUnknown, screenImageVariable)
		expect(t, w.recording(t), conditionCapturing, conditions.True, reasonSavingAudio)
	})
}

// A session belongs to nobody but itself.
func TestDeletingARecorderLeavesTheSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(recordersKind, practice())
		w.record(t)
		w.api.remove(recordersKind, practiceKey)
		w.wait(time.Minute)
		expect(t, w.recording(t), conditionCapturing, conditions.True, reasonSavingAudio)
	})
}

func TestTheScreensNameFits(t *testing.T) {
	r := practice(func(r *recording.Recorder) { r.Metadata.Name = strings.Repeat("a", 253) })
	other := practice(func(r *recording.Recorder) { r.Metadata.Name = strings.Repeat("a", 252) + "b" })
	if got := screenName(&r); len(got) > maxChildName || got == screenName(&other) {
		t.Errorf("the name is %q with %d characters, want at most %d and a name of its own", got, len(got), maxChildName)
	}
}
