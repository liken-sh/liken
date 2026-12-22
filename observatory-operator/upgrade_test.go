package main

import (
	"maps"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/observatory-operator/observatory"
)

const otherSpec = "0000000000000000"

// builtByAnotherVersion gives each pod the digest of a spec that this
// operator does not build. It leaves out what this version adds to a
// pod's annotations, so the pods look like the ones of an older operator.
func (a *fakeAPI) builtByAnotherVersion() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for name, p := range a.objects[podsCollection] {
		next := clone(p)
		annotations := next["metadata"].(map[string]any)["annotations"].(map[string]any)
		annotations[annotationSpec] = otherSpec
		delete(annotations, annotationSource)
		a.store(podsCollection, name, next, "MODIFIED")
	}
}

func (w *world) podUIDs() map[string]string {
	out := map[string]string{}
	for _, name := range w.api.names(podsCollection) {
		p, _ := w.api.object(podsCollection, name)
		out[name] = podUID(p)
	}
	return out
}

func (w *world) specOf(pod string) string {
	p, ok := w.api.object(podsCollection, pod)
	if !ok {
		return "no pod"
	}
	return p["metadata"].(map[string]any)["annotations"].(map[string]any)[annotationSpec].(string)
}

// upgrade stops the operator and starts one that builds other pods.
func (w *world) upgrade() {
	w.settle()
	w.halt()
	w.api.builtByAnotherVersion()
	w.start()
}

// A new version of the operator can build other pods than the ones that
// run. A new pod ends its driver, and a dome or a mount on its way to its
// park would stop there. So the session keeps its pods.
func TestAnUpgradeKeepsThePodsOfASession(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		// busy brings the world to the moment of the upgrade, and finish
		// ends what it started.
		busy, finish func(w *world)
	}{
		{"while nothing moves", func(*world) {}, func(*world) {}},
		{"while the mount parks for the rain", func(w *world) {
			w.indi.move(scope, mountPark)
			w.weather("Alert")
			w.until(5*time.Minute, "the mount does not park", func() bool { return w.indi.parked("east-telescope", scope, mountPark) == "Busy PARK" })
		}, func(w *world) { w.indi.setState("east-telescope", scope, mountPark, "Ok") }},
		{"while the dome parks for the rain", func(w *world) {
			w.indi.move(dome, domePark)
			w.weather("Alert")
			w.until(5*time.Minute, "the dome does not park", func() bool { return strings.HasPrefix(w.indi.parked(site, dome, domePark), "Busy") })
		}, func(w *world) { w.indi.setState(site, dome, domePark, "Ok") }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := readyWorld(t)
				before := w.podUIDs()
				c.busy(w)
				w.upgrade()
				time.Sleep(2 * time.Minute)
				c.finish(w)
				time.Sleep(5 * time.Minute)
				synctest.Wait()
				if after := w.podUIDs(); !maps.Equal(after, before) {
					t.Errorf("the pods are %v, want the pods from before the upgrade: %v", after, before)
				}
				for _, d := range []resource{{kind: observatory.MountKind, meta: observatory.ObjectMeta{Name: "east"}}, {kind: observatory.DomeKind, meta: observatory.ObjectMeta{Name: "lab"}}} {
					if got := w.conditionOn(d.kind, d.name(), observatory.ConditionMoveStopped); got.Status == observatory.ConditionTrue {
						t.Errorf("MoveStopped of %s is True: %s", d, got.Message)
					}
				}
			})
		})
	}
}

// A reservation of another telescope starts the observatory's server again
// while the first one uses it.
func TestAReservationAfterAnUpgradeKeepsTheSharedPods(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		before := w.podUIDs()
		w.upgrade()
		w.reserve("west-tonight", map[string]any{"telescope": "west", "holder": "desktop"})
		w.phase("west-tonight", observatory.ReservationReady, 10*time.Minute)
		after := w.podUIDs()
		for name, uid := range before {
			if after[name] != uid {
				t.Errorf("pod %s was replaced", name)
			}
		}
		if got := w.specOf("west-telescope"); got == otherSpec {
			t.Error("west's own server has the spec of the old version")
		}
	})
}

// The new operator resumes an activation in the step that connects the
// devices, after some of them are connected.
func TestAnActivationThatANewVersionResumesKeepsItsPods(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.indi.hold(camera, "CONNECTION")
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.until(5*time.Minute, "Connect does not run", func() bool {
			r, _ := w.reservation("east-tonight")
			s := stepOf(r, observatory.StepConnect)
			return s.State == observatory.StepRunning
		})
		w.upgrade()
		before := w.podUIDs()
		w.indi.release(camera, "CONNECTION")
		w.phase("east-tonight", observatory.ReservationReady, 5*time.Minute)
		time.Sleep(time.Minute)
		after := w.podUIDs()
		for name, uid := range before {
			if after[name] != uid {
				t.Errorf("pod %s was replaced", name)
			}
		}
	})
}

// A pod of the old version that never gets Ready again has a way out: a
// person deletes it.
func TestADeletedPodGetsTheSpecOfTheNewVersion(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.upgrade()
		w.api.setPodUnready("east-focuser")
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		if got := w.specOf("east-focuser"); got != otherSpec {
			t.Errorf("the spec of the pod that is not ready is %s, want the old one", got)
		}
		w.api.deleteNamed(podsCollection, "east-focuser")
		w.until(2*time.Minute, "the pod is not back", func() bool { return w.specOf("east-focuser") != "no pod" })
		if got := w.specOf("east-focuser"); got == otherSpec {
			t.Error("the new pod has the spec of the old version")
		}
		w.wantConnected("east-telescope", "Focuser Simulator", 2*time.Minute)
	})
}

// The activation failed, and the operator was upgraded before the person
// corrected the spec and retried. The pods of the older operator don't
// record their source, so the new one reads what they run.
func TestARetryAfterAnUpgradeRunsTheCorrectedDriver(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.indi.hold("Focuser Simulator", "CONNECTION")
		w.reserve("east-tonight", map[string]any{"telescope": "east", "holder": "desktop"})
		w.phase("east-tonight", observatory.ReservationFailed, 40*time.Minute)
		w.upgrade()
		before := w.podUIDs()
		w.amend(observatory.FocuserKind, "east", func(spec map[string]any) {
			spec["driver"] = map[string]any{"name": "indi_simulator_wheel"}
		})
		w.settle()
		w.retry("east-tonight")
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		p, _ := w.api.object(podsCollection, "east-focuser")
		if got := mustJSON(p["spec"]); !strings.Contains(got, "EXEC:indi_simulator_wheel") {
			t.Errorf("the focuser's pod is %s, want one that runs indi_simulator_wheel", got)
		}
		after := w.podUIDs()
		delete(before, "east-focuser")
		for name, uid := range before {
			if after[name] != uid {
				t.Errorf("pod %s was replaced", name)
			}
		}
	})
}

// PHD2 reads its camera and its mount from the profile in the ConfigMap,
// so the profile says what an older operator's guider pod runs.
func TestARetryAfterAnUpgradeStartsPHD2WithTheCorrectedGear(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name     string
		change   func(profile string) string
		replaced bool
	}{
		{"another guide camera", func(p string) string { return strings.ReplaceAll(p, "INDIcam=Guide Simulator", "INDIcam=Old Camera") }, true},
		{"only another version's settings", func(p string) string { return strings.ReplaceAll(p, "AutoLoadDarks=0", "AutoLoadDarks=1") }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := readyGuider(t)
				w.settle()
				w.halt()
				w.api.builtByAnotherVersion()
				w.api.mu.Lock()
				files := clone(w.api.objects[configMapsCollection]["east-guider"])
				data := files["data"].(map[string]any)
				data[profileKey] = c.change(data[profileKey].(string))
				w.api.store(configMapsCollection, "east-guider", files, "MODIFIED")
				w.api.mu.Unlock()
				before := w.podUIDs()["east-guider"]
				w.start()
				time.Sleep(3 * time.Minute)
				synctest.Wait()
				if after := w.podUIDs()["east-guider"]; (after != before) != c.replaced || after == "" {
					t.Errorf("the guider's pod was %q and is %q, want it replaced: %t", before, after, c.replaced)
				}
			})
		})
	}
}

// The next session starts with the pods of the new version.
func TestTheSessionAfterAnUpgradeGetsNewPods(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := readyWorld(t)
		w.upgrade()
		w.endIn("east-tonight", "east", time.Minute)
		w.phase("east-tonight", observatory.ReservationReleased, 30*time.Minute)
		w.reserve("east-tomorrow", map[string]any{"telescope": "east", "holder": "desktop"})
		w.phase("east-tomorrow", observatory.ReservationReady, 10*time.Minute)
		for _, name := range w.api.names(podsCollection) {
			if w.specOf(name) == otherSpec {
				t.Errorf("pod %s has the spec of the old version", name)
			}
		}
	})
}

// During a session a pod stays when only this operator's version differs.
// It is replaced when it runs something else than the session asks for,
// as after the retry of a step whose spec a person fixed.
func TestWhichPodsAreReplaced(t *testing.T) {
	t.Parallel()
	east, west := serverRef{observatory.TelescopeKind, "east"}, serverRef{observatory.TelescopeKind, "west"}
	mount := simulator(observatory.MountKind, "east", "indi_simulator_telescope")
	build := func(ref serverRef, d *device) *pod {
		p, _, _, err := devicePod(testNamespace, ref, d, false, "")
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	guiding := func(focalLength float64) *pod {
		guider := &observatory.Guider{Metadata: observatory.ObjectMeta{Name: "east"}}
		_, p, _, err := guiderPod(testNamespace, east, guider, guiderEquipment{camera: "Guide Simulator", focalLength: focalLength})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	old := func(p *pod) *pod {
		p.Metadata.Annotations[annotationSpec] = otherSpec
		return p
	}
	older := func(p *pod) *pod {
		delete(old(p).Metadata.Annotations, annotationSource)
		return p
	}
	storing := func(claim string) *pod {
		p, _, _, err := devicePod(testNamespace, east, simulator(observatory.CameraKind, "east-main", "indi_simulator_ccd"), false, claim)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	claimed := simulator(observatory.MountKind, "east", "indi_simulator_telescope")
	claimed.object.Spec.Claim = []byte(`{"devices":{}}`)
	foreign := func(p *pod) *pod {
		c := &p.Spec.Containers[0]
		c.Image, c.Args = "registry.test/indi:old", []string{"TCP-LISTEN:7625,reuseaddr", "EXEC:indi_simulator_telescope,pipes,setsid"}
		return p
	}
	built := build(east, mount)
	cases := []struct {
		name            string
		running, built  *pod
		idle, inSession bool
	}{
		{"the same pod", build(east, mount), built, false, false},
		{"another version's spec", old(build(east, mount)), built, true, false},
		{"the spec of a version that recorded no source", older(build(east, mount)), built, true, false},
		{"another driver, from a version that recorded no source", older(build(east, simulator(observatory.MountKind, "east", "indi_lx200generic"))), built, true, true},
		{"another outbox, from a version that recorded no source", older(storing("frames")), storing("other-frames"), true, true},
		{"no claim, from a version that recorded no source", older(build(east, mount)), build(east, claimed), true, true},
		{"another image and other arguments, from a version that recorded no source", foreign(older(build(east, mount))), built, true, false},
		{"another driver", build(east, simulator(observatory.MountKind, "east", "indi_lx200generic")), built, true, true},
		{"another server", build(west, mount), built, true, true},
		{"another version's PHD2", old(guiding(200)), guiding(200), true, false},
		{"another focal length for PHD2", guiding(400), guiding(200), true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if idle, inSession := outdated(c.running, c.built, false), outdated(c.running, c.built, true); idle != c.idle || inSession != c.inSession {
				t.Errorf("replaced = %t with no session and %t during one, want %t and %t", idle, inSession, c.idle, c.inSession)
			}
		})
	}
}
