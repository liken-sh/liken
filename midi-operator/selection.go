package main

// Finding the port that a selector describes. A pod that claims a port
// has the same expression in its ResourceClaim, so this file
// evaluates it the way the scheduler does, with the CEL environment that
// it uses. It differs in one way: the scheduler takes the first match,
// and here a second match is a fault, because a guess could play the
// wrong instrument.

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	resourceapi "k8s.io/api/resource/v1"
	"k8s.io/dynamic-resource-allocation/cel"
)

// attributesOf returns the attributes of a port that a selector reads,
// both the selector of a MidiConnection and the one of a ResourceClaim.
// Every port has every attribute, with an empty value for one that the
// device doesn't report, so no expression fails on a missing one.
func attributesOf(port midiPort) map[resourceapi.QualifiedName]resourceapi.DeviceAttribute {
	text := func(value string) resourceapi.DeviceAttribute {
		value = truncate(value, resourceapi.DeviceAttributeMaxValueLength)
		return resourceapi.DeviceAttribute{StringValue: &value}
	}
	number := int64(port.Status.Port)
	return map[resourceapi.QualifiedName]resourceapi.DeviceAttribute{
		"vendor":     text(port.Status.Vendor),
		"product":    text(port.Status.Product),
		"serial":     text(port.Status.Serial),
		"location":   text(port.Status.Location),
		"deviceName": text(port.Status.DeviceName),
		"portName":   text(port.Status.PortName),
		"direction":  text(string(port.Status.Direction)),
		"node":       text(port.Status.Node),
		"port":       {IntValue: &number},
		"device":     text(deviceOf(port)),

		"clock":              text(port.Status.Clock),
		"sequencer":          text(port.Status.Sequencer),
		"sequencerNamespace": text(port.Status.SequencerNamespace),
	}
}

// truncate cuts text to at most limit bytes and never splits a
// character.
func truncate(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit]
}

// problem is why an end of a connection has no usable port.
type problem struct{ reason, message string }

// choice is what one selector chose. port is nil when it chose none.
// others has the names of the other ports that match.
type choice struct {
	port    *midiPort
	others  []string
	problem *problem
}

// finder evaluates selectors against one view of the cluster, so every
// MidiConnection of a pass sees the same ports.
type finder struct {
	// ports is sorted by name.
	ports    []midiPort
	ready    map[string]bool
	compiled *selectors
}

// choose finds the port for one end of a connection. field is from or
// to, for the messages. held is the port that the status names, and it
// stays the choice while it still matches, because plugging in a second
// keyboard must not stop the music.
//
// A port on a machine that isn't Ready counts only when no other port
// matches. It's still the choice then, with a problem, so that a machine
// that stops reporting for a moment keeps its connection.
func (f *finder) choose(ctx context.Context, field string, want direction, end connectionEnd, held string) choice {
	name := "spec." + field + ".selector"
	invalid := func(format string, arguments ...any) choice {
		return choice{problem: &problem{reasonInvalidSelector, name + " " + fmt.Sprintf(format, arguments...)}}
	}
	compiled := f.compiled.compile(end.Selector)
	if compiled.Error != nil {
		return invalid("doesn't compile: %v", compiled.Error)
	}
	// The API server refuses a ResourceClaim whose selector has a higher
	// estimate, so an expression that works here works in a claim too.
	if compiled.MaxCost > resourceapi.CELSelectorExpressionMaxCost {
		return invalid("has an estimated cost of %d, and the most that a ResourceClaim allows is %d", compiled.MaxCost, resourceapi.CELSelectorExpressionMaxCost)
	}

	var matches []*midiPort
	var failure error
	considered := 0
	for index := range f.ports {
		port := &f.ports[index]
		if port.Status.Direction != want {
			continue
		}
		considered++
		matched, _, err := compiled.DeviceMatches(ctx, cel.Device{Driver: domain, Attributes: attributesOf(*port)})
		switch {
		case err != nil && failure == nil:
			failure = fmt.Errorf("the MidiPort %s: %w", port.Metadata.Name, cel.EnhanceRuntimeError(err))
		case matched:
			matches = append(matches, port)
		}
	}
	if slices.ContainsFunc(matches, f.isReady) {
		matches = slices.DeleteFunc(matches, func(port *midiPort) bool { return !f.isReady(port) })
	}

	// The held port comes before a failure, because the port that fails
	// can be the one that somebody just plugged in.
	at := slices.IndexFunc(matches, func(port *midiPort) bool { return port.Metadata.Name == held })
	kind := strings.ToLower(string(want))
	switch {
	case at >= 0:
	case failure != nil:
		return invalid("fails on %v", failure)
	case len(matches) == 0:
		return choice{problem: &problem{reasonNoMatch, fmt.Sprintf("%s matches no %s that is plugged in, out of %d", name, kind, considered)}}
	case len(matches) > 1:
		return choice{problem: &problem{reasonSeveralMatches, fmt.Sprintf(
			"%s matches %d %ss and must match one: %s", name, len(matches), kind, list(namesOf(matches)))}}
	default:
		at = 0
	}

	chosen := choice{port: matches[at]}
	for _, name := range namesOf(matches) {
		if name != chosen.port.Metadata.Name {
			chosen.others = append(chosen.others, name)
		}
	}
	if !f.isReady(chosen.port) {
		chosen.problem = &problem{reasonNodeNotReady, fmt.Sprintf(
			"The MidiPort %s is on the machine %s, which isn't Ready", chosen.port.Metadata.Name, chosen.port.Status.Node)}
	}
	return chosen
}

func (f *finder) isReady(port *midiPort) bool { return f.ready[port.Status.Node] }

func namesOf(ports []*midiPort) []string {
	var names []string
	for _, port := range ports {
		names = append(names, port.Metadata.Name)
	}
	return names
}

// listedPorts is how many ports a message lists. The selector true
// matches every port of the cluster.
const listedPorts = 8

func list(names []string) string {
	if more := len(names) - listedPorts; more > 0 {
		names = append(slices.Clone(names[:listedPorts]), fmt.Sprintf("and %d more", more))
	}
	return strings.Join(names, ", ")
}

// selectors keeps each compiled expression from one pass to the next.
// Compiling costs far more than evaluating.
type selectors struct {
	compiled map[string]cel.CompilationResult
	used     map[string]bool
}

func newSelectors() *selectors {
	return &selectors{compiled: map[string]cel.CompilationResult{}, used: map[string]bool{}}
}

// compile uses the default environment, which is the one that the
// scheduler compiles a stored expression in.
func (s *selectors) compile(expression string) cel.CompilationResult {
	s.used[expression] = true
	result, cached := s.compiled[expression]
	if !cached {
		result = cel.GetCompiler(cel.Features{}).CompileCELExpression(expression, cel.Options{})
		s.compiled[expression] = result
	}
	return result
}

// forgetUnused drops each expression that the last pass didn't use.
func (s *selectors) forgetUnused() {
	for expression := range s.compiled {
		if !s.used[expression] {
			delete(s.compiled, expression)
		}
	}
	clear(s.used)
}
