package main

import (
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	resourceapi "k8s.io/api/resource/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// cluster is what a finder reads.
type cluster struct {
	slices  []resourceapi.ResourceSlice
	classes []resourceapi.DeviceClass
	sources []audioSource
}

// twoInterfaces has a mixer and a second interface on node-1, the
// playback device of the mixer, and a device of another driver.
func twoInterfaces() cluster {
	gpu := slice("node-1", resourceapi.Device{Name: "card0"})
	gpu.Spec.Driver = "gpu.example.com"
	sink := audioDevice("sink-rack", map[string]string{"sink": "rack-out", "vendor": "1397", "product": "00d4"})
	return cluster{
		slices:  []resourceapi.ResourceSlice{slice("node-1", rackDevice(), deskDevice(), sink), gpu},
		classes: []resourceapi.DeviceClass{deviceClass(sourceClass, `device.driver == "audio.liken.sh"`)},
		sources: []audioSource{readySource("rack-usb", "node-1"), readySource("desk-usb", "node-1")},
	}
}

func (c cluster) find(t *testing.T, class, selector string) selection {
	t.Helper()
	return newFinder(newSelectors(), c.slices, c.classes, c.sources, false).find(t.Context(), studio.SourceSelector{Class: class, Selector: selector})
}

func TestASelectorFindsOneSource(t *testing.T) {
	cases := []struct {
		name     string
		selector string
		change   func(c *cluster)
		want     string
	}{
		{"the selector of the manual", rackSelector, func(*cluster) {}, "rack-usb"},
		{"the name of the Source", `device.attributes["audio.liken.sh"].?source.orValue("") == "desk-usb"`, func(*cluster) {}, "desk-usb"},
		{"an attribute with its domain written out", `device.driver == "other.example.com"`, func(c *cluster) {
			bridged := slice("node-1", audioDevice("bridged", map[string]string{"audio.liken.sh/source": "rack-usb"}))
			bridged.Spec.Driver = "other.example.com"
			c.slices = append(c.slices, bridged)
			c.classes = []resourceapi.DeviceClass{deviceClass(sourceClass)}
		}, "rack-usb"},
		{"an incomplete pool of another driver", rackSelector, incompleteGPUs, "rack-usb"},
		{"slices of an older generation don't count", rackSelector, func(c *cluster) {
			old := slice("node-1", rackDevice(), audioDevice("copy", map[string]string{"source": "old", "vendor": "1397", "product": "00d4"}))
			old.Name, old.Spec.Pool.Generation = "old", 0
			c.slices = append(c.slices, old)
			c.slices = append([]resourceapi.ResourceSlice{old}, c.slices...)
		}, "rack-usb"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			state := twoInterfaces()
			c.change(&state)
			got := state.find(t, sourceClass, c.selector)
			want := studio.SelectedSource{Class: sourceClass, Selector: c.selector, Source: c.want, Node: "node-1"}
			if got.problem != nil || got.SelectedSource != want {
				t.Errorf("found %+v with the problem %+v, want %+v", got.SelectedSource, got.problem, want)
			}
		})
	}
}

func TestASelectorThatDoesNotFindOneSourceSaysWhy(t *testing.T) {
	anySource := `device.attributes["audio.liken.sh"].?source.hasValue()`
	cases := []struct {
		name     string
		class    string
		selector string
		change   func(c *cluster)
		status   conditions.Status
		reason   string
		words    []string
	}{
		{"no class", "no-such-class", rackSelector, func(*cluster) {},
			conditions.False, reasonDeviceClassNotFound, []string{`"no-such-class"`}},
		{"no match", sourceClass, `device.attributes["audio.liken.sh"].?vendor.orValue("") == "ffff"`, func(*cluster) {},
			conditions.False, reasonNoMatch, []string{sourceClass}},
		{"two Sources", sourceClass, anySource, func(*cluster) {},
			conditions.False, reasonSeveralMatches, []string{"match 2 devices", "the Source desk-usb", "the Source rack-usb"}},
		{"a tainted device counts", sourceClass, anySource, func(c *cluster) {
			c.slices[0].Spec.Devices[1].Taints = []resourceapi.DeviceTaint{{Key: "audio.liken.sh/unplugged", Effect: resourceapi.DeviceTaintEffectNoSchedule}}
		}, conditions.False, reasonSeveralMatches, []string{"desk-usb", "rack-usb"}},
		{"many matches", sourceClass, "true", func(c *cluster) {
			c.slices = []resourceapi.ResourceSlice{slice("node-1", manyDevices(20)...)}
		}, conditions.False, reasonSeveralMatches, []string{"match 20 devices", "source-00", "source-07", "and 12 more"}},
		{"a playback device", sourceClass, `device.attributes["audio.liken.sh"].?sink.orValue("") == "rack-out"`, func(*cluster) {},
			conditions.False, reasonNotASource, []string{"audio.liken.sh/node-1/sink-rack"}},
		{"a Source that doesn't exist", sourceClass, rackSelector, func(c *cluster) { c.sources = nil },
			conditions.False, reasonSourceNotFound, []string{`"rack-usb"`}},
		{"a Source with no condition", sourceClass, rackSelector, func(c *cluster) { c.sources[0].Status.Conditions = nil },
			conditions.False, reasonSourceNotReady, []string{"hasn't reported"}},
		{"an expression that doesn't compile", sourceClass, "device.attributes[", func(*cluster) {},
			conditions.False, reasonSelectorError, []string{"the selector doesn't compile"}},
		// The sink has no source attribute, so a selector with no guard
		// fails on it. The scheduler would fail the allocation.
		{"an expression that fails on one device", sourceClass, `device.attributes["audio.liken.sh"].source == "rack-usb"`, func(*cluster) {},
			conditions.False, reasonSelectorError, []string{"the selector fails on the device audio.liken.sh/node-1/sink-rack", "no such key: source"}},
		{"a class that fails", sourceClass, rackSelector, func(c *cluster) {
			c.classes = []resourceapi.DeviceClass{deviceClass(sourceClass, `device.attributes["gpu.example.com"].model == "x"`)}
		}, conditions.False, reasonSelectorError, []string{"spec.selectors[0] of the DeviceClass fails"}},
		{"a class that doesn't compile", sourceClass, rackSelector, func(c *cluster) {
			c.classes = []resourceapi.DeviceClass{deviceClass(sourceClass, "true", "nonsense")}
		}, conditions.False, reasonSelectorError, []string{"spec.selectors[1] of the DeviceClass doesn't compile"}},
		{"a class with a selector of another kind", sourceClass, rackSelector, func(c *cluster) {
			c.classes[0].Spec.Selectors = []resourceapi.DeviceSelector{{}}
		}, conditions.False, reasonSelectorError, []string{"spec.selectors[0]", "no CEL expression"}},
		{"one match beside an incomplete pool", sourceClass, rackSelector, func(c *cluster) { c.slices = append(c.slices, partOfAPool("node-2")) },
			conditions.Unknown, reasonPoolIncomplete, []string{"the pool node-2 of the driver audio.liken.sh has 1 of its 2 ResourceSlices"}},
		{"the match is in the incomplete pool", sourceClass, rackSelector, func(c *cluster) {
			c.slices[0].Spec.Pool.ResourceSliceCount = 2
		}, conditions.Unknown, reasonPoolIncomplete, []string{"node-1"}},
		{"no match beside an incomplete pool of Sources", sourceClass, `device.attributes["audio.liken.sh"].?vendor.orValue("") == "ffff"`, func(c *cluster) { c.slices = append(c.slices, partOfAPool("node-2")) },
			conditions.Unknown, reasonPoolIncomplete, []string{"node-2"}},
		{"no match beside an incomplete pool of another driver", sourceClass, `device.attributes["audio.liken.sh"].?vendor.orValue("") == "ffff"`, incompleteGPUs,
			conditions.False, reasonNoMatch, nil},
		{"a match of another driver beside its own incomplete pool", "gpus", "true", func(c *cluster) {
			c.classes = append(c.classes, deviceClass("gpus", `device.driver == "gpu.example.com"`))
			part := partOfAPool("node-2")
			part.Spec.Driver = "gpu.example.com"
			c.slices = append(c.slices, part)
		}, conditions.Unknown, reasonPoolIncomplete, []string{"gpu.example.com"}},
		{"an expression that costs more than the API server allows", sourceClass, costlySelector, func(*cluster) {},
			conditions.False, reasonSelectorError, []string{"estimated cost", "1000000"}},
		// Two matches stay two whatever the missing slice has.
		{"two matches beside an incomplete pool", sourceClass, anySource, func(c *cluster) { c.slices = append(c.slices, partOfAPool("node-2")) },
			conditions.False, reasonSeveralMatches, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			state := twoInterfaces()
			c.change(&state)
			got := state.find(t, c.class, c.selector)
			if got.problem == nil {
				t.Fatalf("found %+v with no problem, want %s", got, c.reason)
			}
			expectCondition(t, []conditions.Condition{{Type: conditionReady, Status: got.problem.status, Reason: got.problem.reason, Message: got.problem.message}},
				conditionReady, c.status, c.reason, c.words...)
			if got.Class != c.class || got.Selector != c.selector {
				t.Errorf("the result has the class %q and the selector %q, want the ones it evaluated", got.Class, got.Selector)
			}
		})
	}
}

// costlySelector has four nested loops over the attributes, whose
// estimated cost is far over the limit.
const costlySelector = `device.attributes.exists(a, device.attributes.exists(b, device.attributes.exists(c, device.attributes.exists(d, a == b && c == d))))`

// incompleteGPUs makes the pool of the other driver incomplete.
func incompleteGPUs(c *cluster) { c.slices[1].Spec.Pool.ResourceSliceCount = 2 }

// partOfAPool is one of the two slices of a node's pool.
func partOfAPool(node string) resourceapi.ResourceSlice {
	part := slice(node)
	part.Spec.Pool.ResourceSliceCount = 2
	return part
}

func manyDevices(count int) []resourceapi.Device {
	var devices []resourceapi.Device
	for i := range count {
		devices = append(devices, audioDevice(fmt.Sprintf("d%02d", i), map[string]string{"source": fmt.Sprintf("source-%02d", i)}))
	}
	return devices
}

// The class excludes the device that the selector would fail on, so the
// selector never runs on it.
func TestTheClassIsEvaluatedBeforeTheSelector(t *testing.T) {
	state := twoInterfaces()
	state.classes = []resourceapi.DeviceClass{deviceClass(sourceClass, `device.driver == "audio.liken.sh"`, `device.attributes["audio.liken.sh"].?source.hasValue()`)}
	got := state.find(t, sourceClass, `device.attributes["audio.liken.sh"].source == "rack-usb"`)
	if got.problem != nil || got.Source != "rack-usb" {
		t.Errorf("found %+v with the problem %+v, want rack-usb", got, got.problem)
	}
}

func TestExpressionsThatAPassDoesNotUseAreForgotten(t *testing.T) {
	compiled := newSelectors()
	compiled.compile("true")
	compiled.compile("false")
	compiled.forgetUnused()
	compiled.compile("true")
	compiled.forgetUnused()
	if got := len(compiled.compiled); got != 1 {
		t.Errorf("%d expressions are kept, want the one in use", got)
	}
}

func TestADeviceClassThatAppearsLater(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.remove(classesPath, sourceClass)
		w.api.put(studio.MixersPath, rackMixer())
		w.api.put(studio.StudiosPath, practiceRoom())
		w.run(t)
		expectCondition(t, w.api.studio(t, "practice-room").Status.Conditions, conditionReady, conditions.False, reasonDeviceClassNotFound, `"audio-source"`)
		expectCondition(t, w.api.mixer(t, "rack").Status.Conditions, conditionReady, conditions.False, reasonDeviceClassNotFound)

		w.api.put(classesPath, deviceClass(sourceClass, `device.driver == "audio.liken.sh"`))
		w.waitForIdle()
		expectCondition(t, w.api.studio(t, "practice-room").Status.Conditions, conditionReady, conditions.True, reasonSourcesReady)
	})
}

func TestASourceKindThatAppearsLater(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.change(func(a *fakeAPI) { a.missing[sourcesPath] = true })
		w.api.remove(sourcesPath, "rack-usb")
		w.api.put(studio.MixersPath, rackMixer())
		w.api.put(studio.StudiosPath, practiceRoom())
		w.run(t)
		expectCondition(t, w.api.studio(t, "practice-room").Status.Conditions, conditionReady, conditions.False, reasonSourceKindMissing, "install audio-operator")
		expectCondition(t, w.api.mixer(t, "rack").Status.Conditions, conditionReachable, conditions.True, reasonAnswers)

		w.api.change(func(a *fakeAPI) { a.missing[sourcesPath] = false })
		w.api.put(sourcesPath, readySource("rack-usb", "node-1"))
		time.Sleep(6 * time.Minute)
		synctest.Wait()
		expectCondition(t, w.api.studio(t, "practice-room").Status.Conditions, conditionReady, conditions.True, reasonSourcesReady)

		// The informer now has a real watch.
		w.api.remove(sourcesPath, "rack-usb")
		w.waitForIdle()
		expectCondition(t, w.api.studio(t, "practice-room").Status.Conditions, conditionReady, conditions.False, reasonSourceNotFound)
	})
}

// Someone installs audio-operator before any sound card is plugged in.
// The kind exists then, and the reason has to change with no Source to
// announce it.
func TestASourceKindThatAppearsWithNoSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.change(func(a *fakeAPI) { a.missing[sourcesPath] = true })
		w.api.remove(sourcesPath, "rack-usb")
		w.api.remove(slicesPath, "node-1-audio")
		w.api.put(studio.MixersPath, rackMixer())
		w.run(t)
		expectCondition(t, w.api.mixer(t, "rack").Status.Conditions, conditionReady, conditions.False, reasonSourceKindMissing)
		w.api.change(func(a *fakeAPI) { a.missing[sourcesPath] = false })
		time.Sleep(6 * time.Minute)
		synctest.Wait()
		expectCondition(t, w.api.mixer(t, "rack").Status.Conditions, conditionReady, conditions.False, reasonNoMatch)
	})
}

// The first pass waits for every watch of the audio. An early one would report that
// the class or the device is missing and post a Warning about it.
func TestTheFirstPassWaitsForEveryWatchOfTheAudio(t *testing.T) {
	for _, path := range []string{sourcesPath, classesPath, slicesPath, studio.MixersPath} {
		t.Run(kinds[path][1], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.api.change(func(a *fakeAPI) { a.slow[path] = 10 * time.Second })
				w.api.put(studio.MixersPath, rackMixer())
				w.api.put(studio.StudiosPath, practiceRoom())
				w.run(t)
				if got := w.api.writeCount(); got != 0 {
					t.Errorf("the operator wrote %d statuses before it read every kind, want none", got)
				}
				time.Sleep(20 * time.Second)
				synctest.Wait()
				expectCondition(t, w.api.studio(t, "practice-room").Status.Conditions, conditionReady, conditions.True, reasonSourcesReady)
				if slices.ContainsFunc(w.api.recorded.About(studio.StudioKind, "practice-room"), func(e events.Event) bool { return e.Type == "Warning" }) {
					t.Error("the operator posted a Warning, want none")
				}
			})
		})
	}
}
