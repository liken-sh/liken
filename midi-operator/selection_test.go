package main

import (
	"strings"
	"testing"
)

func port(name, machine string, status midiPortStatus) midiPort {
	status.Node = machine
	return midiPort{Metadata: metadata{Name: name}, Status: status}
}

// Every attribute can be read on every port, also on one whose device
// reports nothing, and a value over the API's limit is cut.
func TestASelectorReadsEveryAttribute(t *testing.T) {
	full := port("stage-usb-1397-00d4-0123-port-2-source", stage, midiPortStatus{
		Direction: source, Port: 2, PortName: strings.Repeat("é", 40), DeviceName: "XR18", Vendor: "1397", Product: "00d4", Serial: "0123", Location: "3-10",
	})
	empty := port("stage-pci-port-1-source", stage, midiPortStatus{Direction: source, Port: 1})
	cases := []struct {
		name, expression string
		port             midiPort
	}{
		{"vendor", `vendor == "1397"`, full},
		{"product", `product == "00d4"`, full},
		{"serial", `serial == "0123"`, full},
		{"location", `location == "3-10"`, full},
		{"deviceName", `deviceName == "XR18"`, full},
		{"a long portName", `portName == "` + strings.Repeat("é", 32) + `"`, full},
		{"direction", `direction == "Source"`, full},
		{"node", `node == "stage"`, full},
		{"port", `port == 2`, full},
		{"device", `device == "stage-usb-1397-00d4-0123"`, full},
		{"an empty vendor", `vendor == ""`, empty},
		{"an empty serial", `serial == ""`, empty},
		{"an empty deviceName", `deviceName == ""`, empty},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			find := &finder{ports: []midiPort{c.port}, ready: map[string]bool{stage: true}, compiled: newSelectors()}
			got := find.choose(t.Context(), "from", source, connectionEnd{`device.attributes["midi.liken.sh"].` + c.expression}, "")
			if got.port == nil {
				t.Errorf("%s matches nothing: %+v", c.expression, got.problem)
			}
		})
	}
}

func TestChoosingAPort(t *testing.T) {
	sources := func(names ...string) []midiPort {
		var ports []midiPort
		for _, name := range names {
			machine, _, _ := strings.Cut(name, "-")
			ports = append(ports, port(name, machine, midiPortStatus{Direction: source, Port: 1}))
		}
		return ports
	}
	cases := []struct {
		name     string
		ports    []midiPort
		selector string
		held     string
		want     string
		reason   string
		words    string
	}{
		{"one match", sources("stage-a"), "true", "", "stage-a", "", ""},
		{"no port", nil, "true", "", "", reasonNoMatch, "no source"},
		{"only a destination", []midiPort{port("stage-a", stage, midiPortStatus{Direction: destination, Port: 1})}, "true", "", "", reasonNoMatch, "out of 0"},
		{"several", sources("stage-a", "stage-b"), "true", "", "", reasonSeveralMatches, "stage-a, stage-b"},
		{"the held one of several", sources("stage-a", "stage-b"), "true", "stage-b", "stage-b", "", ""},
		{"a held one that is gone", sources("stage-a", "stage-b"), "true", "stage-c", "", reasonSeveralMatches, "stage-a"},
		{"many", sources("stage-a", "stage-b", "stage-c", "stage-d", "stage-e", "stage-f", "stage-g", "stage-h", "stage-i", "stage-j"), "true", "", "", reasonSeveralMatches, "and 2 more"},
		{"a machine that is not ready", sources("dark-a"), "true", "", "dark-a", reasonNodeNotReady, "machine dark"},
		{"a ready machine comes first", sources("dark-a", "stage-b"), "true", "dark-a", "stage-b", "", ""},
		{"an expression that does not compile", sources("stage-a"), "vendor ==", "", "", reasonInvalidSelector, "doesn't compile"},
		{"an expression that is not a condition", sources("stage-a"), `"stage"`, "", "", reasonInvalidSelector, "must evaluate to bool"},
		{"an attribute that does not exist", sources("stage-a"), `device.attributes["midi.liken.sh"].vendro == "09e8"`, "", "", reasonInvalidSelector, "vendro"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			find := &finder{ports: c.ports, ready: map[string]bool{stage: true}, compiled: newSelectors()}
			got := find.choose(t.Context(), "from", source, connectionEnd{c.selector}, c.held)
			var chosen string
			if got.port != nil {
				chosen = got.port.Metadata.Name
			}
			if chosen != c.want {
				t.Errorf("the choice is %q, want %q", chosen, c.want)
			}
			var trouble problem
			if got.problem != nil {
				trouble = *got.problem
			}
			if trouble.reason != c.reason || !strings.Contains(trouble.message, c.words) {
				t.Errorf("the problem is %+v, want the reason %q and a message with %q", trouble, c.reason, c.words)
			}
		})
	}
}
