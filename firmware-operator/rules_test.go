package main

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Two rules that match one device run on neither, and each reports the
// conflict and names the other rule. When one rule is deleted, the
// other runs.
func TestTwoRulesOnOneDeviceConflict(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.api.putFirmware(qhy5lii())
		w.api.putFirmware(named(qhy5lii(), "qhy-fx2"))
		// A rule that arrives after an upload started does not stop
		// it, so both rules must be cached before the device appears.
		w.settle()
		w.api.publish("liken-1", bareChip("1-4.1.2", 12))
		w.settle()

		if got := w.api.created(operatorPodsPath); got != 0 {
			t.Errorf("the operator created %d upload pods, want none", got)
		}
		for rule, other := range map[string]string{"qhy5l-ii": "qhy-fx2", "qhy-fx2": "qhy5l-ii"} {
			e := w.entry(t, rule)
			if e.Result != resultConflict || !strings.Contains(e.Message, other) {
				t.Errorf("the entry of %s is %+v, want Conflict naming %s", rule, e, other)
			}
			if got := uploadCountsOf(t, w.api.firmware(t, rule)); got != (UploadCounts{Conflict: 1}) {
				t.Errorf("status.counts of %s = %+v, want one conflict", rule, got)
			}
			want := []posted{{"Normal", reasonCompiled}, {"Warning", reasonConflict}}
			if got := w.postedAbout(rule); !slices.Equal(got, want) {
				t.Errorf("the Events of %s are %v, want %v", rule, got, want)
			}
		}

		w.api.deleteObject(firmwaresPath, "qhy-fx2")
		w.settle()
		if e := w.entry(t, "qhy5l-ii"); e.Result != resultRunning {
			t.Errorf("after the other rule went, the entry is %+v, want Running", e)
		}
	})
}

// A rule that matches no device writes each upload count as 0, so its
// printer columns show 0 and not an empty cell. An update rule gets no
// counts, so its columns stay empty.
func TestARuleWithNoDevicesWritesZeroCounts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.api.putFirmware(qhy5lii())
		w.settle()

		w.api.mu.Lock()
		status := clone(w.api.objects[firmwaresPath]["qhy5l-ii"])["status"].(map[string]any)
		w.api.mu.Unlock()
		want := map[string]any{"running": 0.0, "loaded": 0.0, "failed": 0.0, "conflict": 0.0}
		if got, _ := status["counts"].(map[string]any); !maps.Equal(got, want) {
			t.Errorf("status.counts = %v, want %v", status["counts"], want)
		}
	})
}

func TestASelectorThatDoesNotCompileIsInvalid(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		broken := qhy5lii()
		broken.Spec.Selector = `device.attributes["liken.sh"].vendor ==`
		w.api.putFirmware(broken)
		w.api.publish("liken-1", bareChip("1-4.1.2", 12))
		w.settle()

		got := w.api.firmware(t, "qhy5l-ii").Status
		if v := got.valid(); v.Status != "False" || v.Reason != reasonSelectorInvalid || v.Message == "" || v.ObservedGeneration != 1 {
			t.Errorf("Valid = %+v, want False, %s, with the compiler's message", v, reasonSelectorInvalid)
		}
		if n := w.api.created(operatorPodsPath); n != 0 {
			t.Errorf("the operator created %d upload pods, want none", n)
		}

		w.api.putFirmware(qhy5lii())
		w.settle()
		if v := w.api.firmware(t, "qhy5l-ii").Status.valid(); v.Status != "True" || v.Reason != reasonCompiled || v.ObservedGeneration != 2 {
			t.Errorf("after the fix Valid = %+v, want True, %s, at generation 2", v, reasonCompiled)
		}
		want := []posted{{"Warning", reasonSelectorInvalid}, {"Normal", reasonCompiled}, {"Normal", reasonUploadStarted}}
		if got := w.postedAbout("qhy5l-ii"); !slices.Equal(got, want) {
			t.Errorf("the Events are %v, want %v", got, want)
		}
	})
}

// firmwareVersion returns the resourceVersion of a Firmware, which each
// write changes.
func (a *fakeAPI) firmwareVersion(name string) any {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.objects[firmwaresPath][name]["metadata"].(map[string]any)["resourceVersion"]
}

// A selector that fails on one device, such as one that reads an
// attribute the device lacks with no has(), counts as no match there
// and still matches the other devices. A device often lacks an optional
// attribute, so the rule stays Valid.
func TestASelectorThatFailsOnADeviceSkipsItAndNamesItInValid(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		rule := qhy5lii()
		rule.Spec.Selector = `device.attributes["liken.sh"].product == "0920" || device.attributes["liken.sh"].serial == "abc"`
		w.api.putFirmware(rule)
		w.api.publish("liken-1", camera("1-7", 4), camera("1-4", 3), bareChip("1-9", 5))
		w.settle()

		if e := w.entry(t, "qhy5l-ii"); e.Device != "usb-1-9" || e.Result != resultRunning {
			t.Errorf("the entry is %+v, want usb-1-9 Running", e)
		}
		want := "The selectors compile. The selector returns an error on 2 devices, so the rule does not match them: " +
			"usb-1-4 on liken-1: no such key: serial; usb-1-7 on liken-1: no such key: serial"
		if v := w.api.firmware(t, "qhy5l-ii").Status.valid(); v.Status != "True" || v.Reason != reasonCompiled || v.Message != want {
			t.Errorf("Valid = %+v, want True, %s, with the message %q", v, reasonCompiled, want)
		}

		// The slice lists the same devices in another order, and one has
		// enumerated again.
		written := w.api.firmwareVersion("qhy5l-ii")
		w.api.publish("liken-1", camera("1-4", 8), bareChip("1-9", 5), camera("1-7", 4))
		w.settle()
		if got := w.api.firmwareVersion("qhy5l-ii"); got != written {
			t.Errorf("the status was written again at resourceVersion %v, want it left at %v", got, written)
		}

		w.api.publish("liken-1", bareChip("1-9", 5))
		w.settle()
		if v := w.api.firmware(t, "qhy5l-ii").Status.valid(); v.Message != "The selectors compile" {
			t.Errorf("after the devices left, the message is %q, want none of them in it", v.Message)
		}
		events := []posted{{"Normal", reasonCompiled}, {"Normal", reasonUploadStarted}}
		if got := w.postedAbout("qhy5l-ii"); !slices.Equal(got, events) {
			t.Errorf("the Events are %v, want %v", got, events)
		}
	})
}

// The troubleshoot guide gives both of these ways to read an attribute
// that a device can lack.
func TestASelectorCanReadAMissingAttributeWithNoError(t *testing.T) {
	for _, expression := range []string{
		`has(device.attributes["liken.sh"].serial) && device.attributes["liken.sh"].serial == "abc"`,
		`device.attributes["liken.sh"].serial == "abc" && device.attributes["liken.sh"].product == "0920"`,
	} {
		selector, err := newSelectors().compile(expression)
		if err != nil {
			t.Fatalf("compiling %s: %v", expression, err)
		}
		d := devicesOf(sliceOf("liken-1", camera("1-4", 3)))[0]
		if matched, err := matches(t.Context(), selector, d); matched || err != nil {
			t.Errorf("%s returned %v, %v, want false and no error", expression, matched, err)
		}
	}
}

func TestValidNamesAtMostFiveSkippedDevices(t *testing.T) {
	const start = "The selectors compile. The selector returns an error on "
	for _, c := range []struct {
		skipped []string
		want    string
	}{
		{nil, "The selectors compile"},
		{[]string{"a"}, start + "1 device, so the rule does not match it: a"},
		{[]string{"a", "b", "c", "d", "e"}, start + "5 devices, so the rule does not match them: a; b; c; d; e"},
		{[]string{"a", "b", "c", "d", "e", "f", "g"}, start + "7 devices, so the rule does not match them: a; b; c; d; e; and 2 more"},
	} {
		if got := validity(nil, c.skipped); got.Status != "True" || got.Message != c.want {
			t.Errorf("with %d skipped devices Valid = %+v, want True with the message %q", len(c.skipped), got, c.want)
		}
	}
}

// A machine with no Machine object has no labels, so a rule with
// spec.machines does not run there.
func TestSpecMachinesLimitsTheRule(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.api.putMachine("liken-1", map[string]string{"observatory": "true"})
		w.api.putMachine("stick-1", nil)
		rule := qhy5lii()
		rule.Spec.Machines = &metav1.LabelSelector{MatchLabels: map[string]string{"observatory": "true"}}
		w.api.putFirmware(rule)
		w.api.publish("liken-1", bareChip("1-4.1.2", 12))
		w.api.publish("stick-1", bareChip("1-2", 5))
		w.api.publish("node-9", bareChip("1-2", 7))
		w.settle()

		uploads := w.api.uploads(t)
		if len(uploads) != 1 || uploads[0].Spec.NodeSelector["kubernetes.io/hostname"] != "liken-1" {
			t.Errorf("the upload pods are %+v, want one on liken-1", uploads)
		}
	})
}

func TestSpecMachinesThatDoesNotParseIsInvalid(t *testing.T) {
	_, err := filterMachines(&metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "a", Operator: "Near"}}}, nil)
	if v := validity(err, nil); v.Status != "False" || v.Reason != reasonSelectorInvalid {
		t.Errorf("Valid = %+v, want False, %s", v, reasonSelectorInvalid)
	}
}

// Only a device with an address, a bus number, and a device number has
// a usbfs node to write to.
func TestOnlyADeviceWithAUSBNodeIsReachable(t *testing.T) {
	gpu := sliceOf("liken-1")
	gpu.Spec.Devices = []sliceDevice{{Name: "pci-0000-00-02-0"}}
	cases := []struct {
		name  string
		slice resourceSlice
		want  int
	}{
		{"a USB device", sliceOf("liken-1", bareChip("1-4", 3)), 1},
		{"a PCI device", gpu, 0},
		{"a USB sound card with MIDI ports", soundCardWithMIDI(), 1},
		{"a slice with no node", sliceOf("", bareChip("1-4", 3)), 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := len(devicesOf(c.slice)); got != c.want {
				t.Errorf("%d devices, want %d", got, c.want)
			}
		})
	}
}

func TestAMachineThatGainsTheLabelGetsTheUpload(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.api.putMachine("liken-1", nil)
		rule := qhy5lii()
		rule.Spec.Machines = &metav1.LabelSelector{MatchLabels: map[string]string{"observatory": "true"}}
		w.api.putFirmware(rule)
		w.api.publish("liken-1", bareChip("1-4.1.2", 12))
		w.settle()
		if got := w.api.created(operatorPodsPath); got != 0 {
			t.Fatalf("before the label the operator created %d upload pods, want none", got)
		}
		w.api.putMachine("liken-1", map[string]string{"observatory": "true"})
		w.settle()

		if got := w.api.created(operatorPodsPath); got != 1 {
			t.Errorf("after the label the operator created %d upload pods, want 1", got)
		}
	})
}
