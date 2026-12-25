package main

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
)

// startedUpload returns a world in which the qhy5l-ii rule has started
// an upload to a bare chip on liken-1.
func startedUpload(t *testing.T) *world {
	w := startWorld(t)
	w.api.putFirmware(qhy5lii())
	w.api.publish("liken-1", bareChip("1-4.1.2", 12))
	w.settle()
	return w
}

func TestAMatchingDeviceGetsOneUploadPod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startedUpload(t)
		upload := w.onlyUpload(t)
		rule := w.api.firmware(t, "qhy5l-ii")
		spec, loader := upload.Spec, upload.Spec.Containers[0]

		checks := []struct {
			name string
			ok   bool
		}{
			{"the pod's name", upload.Metadata.Name == uploadPodName("qhy5l-ii", 1, appearance{"liken-1", "1-4.1.2", 12})},
			{"the node selector", spec.NodeSelector["kubernetes.io/hostname"] == "liken-1" && len(spec.NodeSelector) == 1},
			{"the restart policy", spec.RestartPolicy == "Never"},
			{"the deadline", spec.ActiveDeadlineSeconds != nil && *spec.ActiveDeadlineSeconds == 300},
			{"the owner", len(upload.Metadata.OwnerReferences) == 1 &&
				upload.Metadata.OwnerReferences[0] == ownerReference{firmwareAPIVersion, firmwareKind, "qhy5l-ii", rule.Metadata.UID}},
			{"the label", upload.Metadata.Labels[uploadLabel] == "true" && upload.Metadata.Labels["app.kubernetes.io/managed-by"] == component},
			{"the record", upload.Metadata.Annotations[firmwareKey] == "qhy5l-ii" && upload.Metadata.Annotations[generationKey] == "1" &&
				upload.Metadata.Annotations[machineKey] == "liken-1" && upload.Metadata.Annotations[addressKey] == "1-4.1.2" &&
				upload.Metadata.Annotations[deviceNumberKey] == "12" && upload.Metadata.Annotations[deviceKey] == "usb-1-4-1-2"},
			{"the image", loader.Image == "ghcr.io/liken-sh/indi-qhy:test"},
			{"the command", slices.Equal(loader.Command, qhy5lii().Spec.Upload.Command)},
			{"LIKEN_DEVICE", slices.Equal(loader.Env, []envVar{{deviceVariable, "/dev/bus/usb/001/012"}})},
			{"the claim", slices.Equal(spec.ResourceClaims, []podResourceClaim{{uploadClaim, upload.Metadata.Name}}) &&
				slices.Equal(loader.Resources.Claims, []containerClaim{{uploadClaim}})},
			{"no token", spec.AutomountServiceAccountToken != nil && !*spec.AutomountServiceAccountToken},
			{"no service links", spec.EnableServiceLinks != nil && !*spec.EnableServiceLinks},
			{"a user that is not root", *spec.SecurityContext.RunAsNonRoot && *spec.SecurityContext.RunAsUser == 1000 && *spec.SecurityContext.RunAsGroup == 1000},
			{"seccomp", spec.SecurityContext.SeccompProfile.Type == "RuntimeDefault"},
			{"no escalation", !*loader.SecurityContext.AllowPrivilegeEscalation},
			{"a read-only root", *loader.SecurityContext.ReadOnlyRootFilesystem},
			{"no capabilities", slices.Equal(loader.SecurityContext.Capabilities.Drop, []string{"ALL"})},
			{"the log in the termination message", loader.TerminationMessagePolicy == "FallbackToLogsOnError"},
		}
		// t.Run is not allowed inside a synctest bubble, so each
		// check puts its own name in its error message.
		for _, c := range checks {
			if !c.ok {
				t.Errorf("%s is wrong in the upload pod %+v", c.name, upload)
			}
		}
	})
}

func TestTheUploadPodsClaimSelectsTheAppearance(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startedUpload(t)
		upload := w.onlyUpload(t)
		claims := w.api.claims(t)
		if len(claims) != 1 {
			t.Fatalf("%d claims, want 1", len(claims))
		}
		claim := claims[0]

		if claim.Metadata.Name != upload.Metadata.Name {
			t.Errorf("the claim's name is %s, want the pod's, %s", claim.Metadata.Name, upload.Metadata.Name)
		}
		want := []ownerReference{{"v1", "Pod", upload.Metadata.Name, upload.Metadata.UID}}
		if !slices.Equal(claim.Metadata.OwnerReferences, want) {
			t.Errorf("the claim's owners are %+v, want %+v", claim.Metadata.OwnerReferences, want)
		}
		requests := claim.Spec.Devices.Requests
		if len(requests) != 1 || requests[0].Name != uploadClaim || requests[0].Exactly.DeviceClassName != uploadClass {
			t.Fatalf("the claim requests %+v, want one device of %s", requests, uploadClass)
		}
		selector := requests[0].Exactly.Selectors[0].CEL.Expression
		wantSelector := `device.attributes["liken.sh"].address == "1-4.1.2" && has(device.attributes["liken.sh"].deviceNumber) && device.attributes["liken.sh"].deviceNumber == 12`
		if selector != wantSelector {
			t.Errorf("the claim selects %s, want %s", selector, wantSelector)
		}
	})
}

// The claim's selector compiles in the CEL environment of a
// DeviceClass.
func TestTheClaimSelectorMatchesOnlyItsAppearance(t *testing.T) {
	selector, err := newSelectors().compile(claimSelector(appearance{"liken-1", "1-4.1.2", 12}))
	if err != nil {
		t.Fatalf("compiling the claim selector: %v", err)
	}
	cases := []struct {
		name   string
		device usb
		want   bool
	}{
		{"the appearance", bareChip("1-4.1.2", 12), true},
		{"the next appearance in the port", bareChip("1-4.1.2", 13), false},
		{"another port", bareChip("1-4.1.3", 12), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := devicesOf(sliceOf("liken-1", c.device))[0]
			if got, err := matches(t.Context(), selector, d); got != c.want || err != nil {
				t.Errorf("matches = %v, %v, want %v and no error", got, err, c.want)
			}
		})
	}
}

// The scheduler evaluates the claim on every device of the machine, and
// one evaluation error fails the claim. machine-operator publishes the
// MIDI ports of a USB sound card as a second device with the card's
// address and no usbfs node.
func TestTheClaimSelectsOnlyTheHalfOfASoundCardWithTheUSBFSNode(t *testing.T) {
	selector, err := newSelectors().compile(claimSelector(appearance{"liken-1", "1-4:1.0", 8}))
	if err != nil {
		t.Fatalf("compiling the claim selector: %v", err)
	}
	var selected []string
	for _, item := range soundCardWithMIDI().Spec.Devices {
		matched, err := matches(t.Context(), selector, device{attributes: item.Attributes})
		if err != nil {
			t.Errorf("evaluating the claim on %s: %v", item.Name, err)
		}
		if matched {
			selected = append(selected, item.Name)
		}
	}
	if want := []string{"usb-1-4-1-0"}; !slices.Equal(selected, want) {
		t.Errorf("the claim selects %q, want %q", selected, want)
	}
}

// soundCardWithMIDI is the slice of a machine with one USB sound card
// that has MIDI ports.
func soundCardWithMIDI() resourceSlice {
	slice := sliceOf("liken-1", usb{address: "1-4:1.0", vendor: "1397", product: "0509", busNumber: 1, devNumber: 8})
	midi := sliceDevice{Name: "usb-1-4-1-0-midi", Attributes: maps.Clone(slice.Spec.Devices[0].Attributes)}
	delete(midi.Attributes, "busNumber")
	delete(midi.Attributes, "deviceNumber")
	slice.Spec.Devices = append(slice.Spec.Devices, midi)
	return slice
}

// sliceOf builds the slice that machine-operator publishes for a
// machine's devices.
func sliceOf(machine string, devices ...usb) resourceSlice {
	var slice resourceSlice
	slice.Spec.Driver, slice.Spec.NodeName = driverName, machine
	for _, d := range devices {
		slice.Spec.Devices = append(slice.Spec.Devices, d.sliceDevice())
	}
	return slice
}

func TestAStartedUploadIsRunningInTheStatus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startedUpload(t)
		e := w.entry(t, "qhy5l-ii")
		want := deviceEntry{Machine: "liken-1", Device: "usb-1-4-1-2", Address: "1-4.1.2", DeviceNumber: 12, Generation: 1, Result: resultRunning}
		e.Message, e.Time = "", ""
		if e != want {
			t.Errorf("the entry is %+v, want %+v", e, want)
		}
		if got := uploadCountsOf(t, w.api.firmware(t, "qhy5l-ii")); got != (UploadCounts{Running: 1}) {
			t.Errorf("status.counts = %+v, want one running", got)
		}
		want2 := []posted{{"Normal", reasonCompiled}, {"Normal", reasonUploadStarted}}
		if got := w.postedAbout("qhy5l-ii"); !slices.Equal(got, want2) {
			t.Errorf("the Events are %v, want %v", got, want2)
		}
	})
}

func TestADeviceTheRuleDoesNotMatchGetsNoPod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.api.putFirmware(qhy5lii())
		w.api.publish("liken-1", camera("1-4.1.2", 13))
		w.settle()

		if got := len(w.api.uploads(t)); got != 0 {
			t.Errorf("%d upload pods, want none", got)
		}
		if got := w.api.firmware(t, "qhy5l-ii").Status.Devices; len(got) != 0 {
			t.Errorf("status.devices = %+v, want none", got)
		}
	})
}

// A pod name starts with the rule's name so that a person can read it.
func TestTheUploadPodsNameIsADNSLabel(t *testing.T) {
	a := appearance{"liken-1", "1-4.1.2", 12}
	cases := []struct {
		name, rule, wantPrefix string
	}{
		{"a short rule", "qhy5l-ii", "qhy5l-ii-"},
		{"a long rule", strings.Repeat("a", 49) + "-b" + strings.Repeat("c", 20), strings.Repeat("a", 49) + "-"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := uploadPodName(c.rule, 1, a)
			if len(got) > 63 || !strings.HasPrefix(got, c.wantPrefix) || strings.Contains(got, "--") {
				t.Errorf("uploadPodName = %q, want at most 63 characters that start with %q", got, c.wantPrefix)
			}
		})
	}
}

// When the create of an upload pod returns 409 because a pod the watch
// has not seen exists, the operator reads that pod and creates a claim
// that it owns.
func TestACreateThatMeetsAnExistingPodClaimsForIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := startFakeAPI(t)
		api.putFirmware(qhy5lii())
		chip := bareChip("1-4.1.2", 12)
		rule := api.firmware(t, "qhy5l-ii")
		hidden := buildUploadPod(&rule, devicesOf(sliceOf("liken-1", chip))[0], operatorNS)
		// Without the upload label, the watch never receives the pod.
		hidden.Metadata.Labels = nil
		api.putUpload(hidden)
		w := &world{api: api}
		w.run(t)
		w.api.publish("liken-1", chip)
		w.settle()

		claims := w.api.claims(t)
		if len(claims) != 1 || claims[0].Metadata.OwnerReferences[0].UID != "uid-earlier" {
			t.Errorf("the claims are %+v, want one owned by the pod that exists", claims)
		}
		if e := w.entry(t, "qhy5l-ii"); e.Result != resultRunning {
			t.Errorf("the entry is %+v, want Running", e)
		}
	})
}
