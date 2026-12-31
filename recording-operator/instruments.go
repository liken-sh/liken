package main

// The instruments of a session: which MIDI ports the Studio names, and
// which of them a pod can claim now.

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// instrumentsOf returns the instruments for a snapshot. A Studio whose
// instruments aren't known gives them without ports, because nothing about
// MIDI can keep a session from starting.
func (c *cluster) instrumentsOf(from studio.Studio, tracks []studio.WiredChannel) []recording.Instrument {
	current, _ := from.CurrentInstruments()
	requests := sessionRequests{requestNames{}, map[device]string{}}
	var instruments []recording.Instrument
	for _, wired := range from.Spec.Instruments {
		held := recording.Instrument{Name: wired.Name, Synthesizer: wired.Synthesizer}
		if player, found := c.synthesizers[wired.Synthesizer]; found {
			held.Parts = player.parts()
		}
		if at := slices.IndexFunc(current, func(s studio.InstrumentStatus) bool { return s.Name == wired.Name }); at >= 0 {
			held.Returns = returnsIn(current[at], tracks)
			for _, port := range current[at].Ports {
				if port.Role != studio.RoleIn && port.Class != "" && port.Selector != "" {
					held.Ports = append(held.Ports, recording.Port{
						Name: port.Name, Role: string(port.Role), Request: requests.of(port), Class: port.Class, Selector: port.Selector,
					})
				}
			}
		}
		instruments = append(instruments, held)
	}
	return instruments
}

// returnsIn returns the tracks that carry an instrument's sound.
func returnsIn(instrument studio.InstrumentStatus, tracks []studio.WiredChannel) []string {
	var names []string
	for _, each := range instrument.Returns {
		if slices.ContainsFunc(tracks, func(t studio.WiredChannel) bool { return t.Name == each.Channel }) {
			names = append(names, each.Channel)
		}
	}
	return names
}

// sessionRequests gives the ports of a session their requests. Two
// instruments that are played from one keyboard name the same port, and it
// has one request, because each request takes a virtual cable.
type sessionRequests struct {
	names  requestNames
	byPort map[device]string
}

// device is what selects a port in a claim.
type device struct{ class, selector string }

func (s sessionRequests) of(port studio.InstrumentPort) string {
	wanted := device{port.Class, port.Selector}
	if _, found := s.byPort[wanted]; !found {
		s.byPort[wanted] = s.names.next(port.Name)
	}
	return s.byPort[wanted]
}

// distinct returns the first port of each request.
func distinct(ports []recording.Port) []recording.Port {
	var first []recording.Port
	for _, port := range ports {
		if !slices.ContainsFunc(first, func(p recording.Port) bool { return p.Request == port.Request }) {
			first = append(first, port)
		}
	}
	return first
}

// requestNames gives each request of a claim a name of its own.
type requestNames map[string]bool

var (
	notInRequest    = regexp.MustCompile(`[^a-z0-9]+`)
	numbersAtTheEnd = regexp.MustCompile(`(-[0-9]+)+$`)
)

// next returns a DNS label for a port, and adds a number when an earlier
// port has it. No two names differ only in what deviceVariable replaces.
//
// No name ends with a hyphen and a number. midi-operator's driver also sets
// MIDI_DEVICE_KEYS_1 for the first device of the request keys, and the
// request keys-1 would have the same variable. So the port keys-1 gets the
// request keys1.
func (n requestNames) next(port string) string {
	name := strings.Trim(notInRequest.ReplaceAllString(strings.ToLower(port), "-"), "-")
	if name == "" {
		name = "port"
	}
	name = numbersAtTheEnd.ReplaceAllStringFunc(shorten(name, 50), func(numbers string) string { return strings.ReplaceAll(numbers, "-", "") })
	wanted := name
	for count := 2; n[name]; count++ {
		name = fmt.Sprintf("%s%d", wanted, count)
	}
	n[name] = true
	return name
}

// deviceVariable returns the environment variable in which midi-operator's
// driver puts the device of a request.
func deviceVariable(request string) string {
	return "MIDI_DEVICE_" + strings.ToUpper(strings.ReplaceAll(request, "-", "_"))
}

// portsNow returns the ports of a session's snapshot that a pod beside the
// audio interface can claim now. A pod that claims another one would stay
// Pending. The snapshot fixes the selectors, so a port whose selector was
// edited since then doesn't count. midiPorts has the MidiPort of each one.
func (c *cluster) portsNow(r *recording.Recording) (ports []recording.Port, midiPorts []string) {
	from, found := c.studios[r.Metadata.Namespace+"/"+r.Spec.Studio]
	if !found {
		return nil, nil
	}
	current, err := from.CurrentInstruments()
	if err != nil {
		return nil, nil
	}
	machine := ""
	for _, source := range from.Status.Sources {
		if source.Source == r.Status.Snapshot.Source {
			machine = source.Node
		}
	}
	for _, instrument := range r.Status.Snapshot.Instruments {
		at := slices.IndexFunc(current, func(s studio.InstrumentStatus) bool { return s.Name == instrument.Name })
		if at < 0 {
			continue
		}
		for _, port := range instrument.Ports {
			now := current[at].NotePorts()
			if is := slices.IndexFunc(now, func(now studio.InstrumentPort) bool {
				return now.Name == port.Name && now.Class == port.Class && now.Selector == port.Selector && (machine == "" || now.Node == machine)
			}); is >= 0 {
				ports, midiPorts = append(ports, port), append(midiPorts, now[is].MidiPort)
			}
		}
	}
	return ports, midiPorts
}
