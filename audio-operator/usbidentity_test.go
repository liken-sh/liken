package main

import (
	"encoding/json"
	"maps"
	"os"
	"strings"
	"testing"

	resourcev1 "k8s.io/api/resource/v1"
	"k8s.io/dynamic-resource-allocation/cel"
)

// The cards a claim has to tell apart: an interface with a serial, one
// without, and the onboard card of the machine.
var (
	usbCardWithSerial = cardIdentity{
		Bus: usbBus, Name: "XR18", Vendor: "1397", Product: "00d4", Serial: "A34004801402",
	}
	usbCardWithNoSerial = cardIdentity{Bus: usbBus, Name: "XR18", Vendor: "1397", Product: "00d4"}
	onboardCard         = cardIdentity{Bus: pciBus, Name: "HDA Intel PCH"}
)

func captureDevice(card cardIdentity) SliceDevice {
	output := named(alsaEndpoint{Card: 1, PCM: 0, Capture: true, Identity: card})
	return sliceDevices(output, nil, outputGraph(nil))[0]
}

// identityAttributes returns the attributes of a device that name the
// hardware of its card.
func identityAttributes(t *testing.T, device SliceDevice) map[string]string {
	t.Helper()
	found := map[string]string{}
	for _, name := range []string{"vendor", "product", "serial", "cardName"} {
		if _, published := device.Attributes[name]; published {
			found[name] = stringAttribute(t, device, name)
		}
	}
	return found
}

func TestSliceDevicesPublishesTheIdentityOfACard(t *testing.T) {
	longSerial := strings.Repeat("a", maxAttributeLength+1)
	cases := []struct {
		name string
		card cardIdentity
		want map[string]string
	}{
		{
			name: "a USB card with a serial",
			card: usbCardWithSerial,
			want: map[string]string{"vendor": "1397", "product": "00d4", "serial": "A34004801402", "cardName": "XR18"},
		},
		{
			name: "a USB card with no serial",
			card: usbCardWithNoSerial,
			want: map[string]string{"vendor": "1397", "product": "00d4", "cardName": "XR18"},
		},
		{
			name: "an onboard card",
			card: onboardCard,
			want: map[string]string{"cardName": "HDA Intel PCH"},
		},
		{
			name: "a card that reports nothing",
			card: cardIdentity{Bus: usbBus},
			want: map[string]string{},
		},
		{
			name: "a serial over the attribute limit",
			card: cardIdentity{Bus: usbBus, Serial: longSerial},
			want: map[string]string{"serial": longSerial[:maxAttributeLength]},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := identityAttributes(t, captureDevice(tc.card))
			if !maps.Equal(got, tc.want) {
				t.Errorf("attributes = %v, want %v", got, tc.want)
			}
		})
	}
}

// product on an HDMI output is the monitor's product code, and claims
// select on it.
func TestSliceDevicesKeepsTheMonitorsProductOnAnHDMIOutput(t *testing.T) {
	output := hdmiOutput(t, 0, 3)
	output.Identity = onboardCard
	device := sliceDevices([]alsaEndpoint{output}, nil, outputGraph(nil))[0]

	got := identityAttributes(t, device)
	want := map[string]string{"product": "5b09", "cardName": "HDA Intel PCH"}
	if !maps.Equal(got, want) {
		t.Errorf("attributes = %v, want %v", got, want)
	}
}

// A pass that computes the same devices that the API server stores
// writes nothing.
func TestSliceDevicesWithACardIdentityEqualTheStoredSlice(t *testing.T) {
	computed := []SliceDevice{captureDevice(usbCardWithSerial)}
	raw, err := json.Marshal(computed)
	if err != nil {
		t.Fatalf("encoding the devices: %v", err)
	}
	var stored []SliceDevice
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatalf("decoding the devices: %v", err)
	}
	if !sameDevices(stored, []SliceDevice{captureDevice(usbCardWithSerial)}) {
		t.Errorf("the stored devices %s differ from the computed ones", raw)
	}
}

// guideSelector returns the CEL selector that the claim guide shows
// under the comment, so this test evaluates the text that a person
// copies.
func guideSelector(t *testing.T, comment string) string {
	t.Helper()
	raw, err := os.ReadFile("docs/content/docs/guides/claim.md")
	if err != nil {
		t.Fatalf("reading the claim guide: %v", err)
	}
	_, after, found := strings.Cut(string(raw), "    # "+comment+"\n")
	if !found {
		t.Fatalf("the claim guide has no selector under %q", comment)
	}
	selector, _, _ := strings.Cut(after, "\n\n")
	return selector
}

func TestTheClaimGuideSelectsAUSBInterfaceByItsModel(t *testing.T) {
	expression := guideSelector(t, "a USB interface, by vendor and product")
	selector := cel.GetCompiler(cel.Features{}).CompileCELExpression(expression, cel.Options{})
	if selector.Error != nil {
		t.Fatalf("compiling %q: %v", expression, selector.Error)
	}
	hdmi := hdmiOutput(t, 0, 3)
	hdmi.Identity = onboardCard
	cases := []struct {
		name   string
		device SliceDevice
		want   bool
	}{
		{"a USB card with a serial", captureDevice(usbCardWithSerial), true},
		{"a USB card with no serial", captureDevice(usbCardWithNoSerial), true},
		{"an onboard analog card", captureDevice(onboardCard), false},
		{"an HDMI output", sliceDevices([]alsaEndpoint{hdmi}, nil, outputGraph(nil))[0], false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// The API's attribute type and the slice's have the same JSON.
			raw, err := json.Marshal(tc.device.Attributes)
			if err != nil {
				t.Fatalf("encoding the attributes: %v", err)
			}
			var attributes map[resourcev1.QualifiedName]resourcev1.DeviceAttribute
			if err := json.Unmarshal(raw, &attributes); err != nil {
				t.Fatalf("decoding the attributes: %v", err)
			}

			got, _, err := selector.DeviceMatches(t.Context(), cel.Device{Driver: DriverName, Attributes: attributes})
			if err != nil {
				t.Fatalf("evaluating the selector: %v", err)
			}
			if got != tc.want {
				t.Errorf("matched = %v, want %v", got, tc.want)
			}
		})
	}
}

// The API server stores an invalid byte as a replacement character. A
// name cut inside a character would then never equal the stored one, and
// every pass would write the slice again.
func TestALongNameIsCutBetweenCharacters(t *testing.T) {
	name := strings.Repeat("a", maxAttributeLength-1) + "é"

	if got, want := attributeString(name), strings.Repeat("a", maxAttributeLength-1); got != want {
		t.Errorf("attributeString(%q) = %q, want %q", name, got, want)
	}
}
