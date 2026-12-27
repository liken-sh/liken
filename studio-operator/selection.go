package main

// Finding the Source that a class and a selector describe. The scheduler
// allocates a device for a ResourceClaim with the same two values, so
// this file evaluates them the way the scheduler does, with the CEL
// environment that it uses. It differs in one way: the scheduler takes
// the first match, and here a second match is a fault, because a
// recording of the wrong interface can't be repeated.

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	resourceapi "k8s.io/api/resource/v1"
	"k8s.io/dynamic-resource-allocation/cel"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// device is one device of a complete pool.
type device struct {
	driver, pool, node string
	resourceapi.Device
}

func (d device) String() string { return d.driver + "/" + d.pool + "/" + d.Name }

// sourceName returns the name of the Source that the device is, and an
// empty string for any other device. An attribute with no domain belongs
// to the domain of its driver.
func (d device) sourceName() string {
	name := resourceapi.QualifiedName(audioDriver + "/" + sourceAttribute)
	if d.driver == audioDriver {
		if attribute, short := d.Attributes[sourceAttribute]; short && attribute.StringValue != nil {
			return *attribute.StringValue
		}
	}
	if attribute, qualified := d.Attributes[name]; qualified && attribute.StringValue != nil {
		return *attribute.StringValue
	}
	return ""
}

// problem is why a selection isn't usable. status is Unknown when the
// operator can't tell yet.
type problem struct {
	status  conditions.Status
	reason  string
	message string
}

func failed(reason, format string, arguments ...any) *problem {
	return &problem{status: conditions.False, reason: reason, message: fmt.Sprintf(format, arguments...)}
}

// selection is what a class and a selector found. problem is nil when
// they found one Source that is ready.
type selection struct {
	studio.SelectedSource
	problem *problem
}

// finder evaluates selectors against one view of the cluster. A pass
// builds one, so every Studio and Mixer of the pass sees the same
// devices.
type finder struct {
	// sourceKindMissing is true when the cluster has no Source kind.
	sourceKindMissing bool
	sources           map[string]audioSource
	midi              midiView
	classes           map[string]resourceapi.DeviceClass
	devices           []device
	// incomplete has each pool that lacks some of its slices.
	incomplete []incompletePool

	compiled *selectors
	found    map[studio.SourceSelector]selection
}

func newFinder(compiled *selectors, slices []resourceapi.ResourceSlice, classes []resourceapi.DeviceClass, sources []audioSource, sourceKindMissing bool) *finder {
	f := &finder{
		sourceKindMissing: sourceKindMissing,
		sources:           map[string]audioSource{},
		classes:           map[string]resourceapi.DeviceClass{},
		compiled:          compiled,
		found:             map[studio.SourceSelector]selection{},
	}
	f.devices, f.incomplete = completePools(slices)
	for _, class := range classes {
		f.classes[class.Name] = class
	}
	for _, source := range sources {
		f.sources[source.Metadata.Name] = source
	}
	return f
}

// incompletePool is a pool whose driver hasn't published every slice of
// it, or whose slices haven't all reached the operator.
type incompletePool struct{ driver, description string }

// completePools returns the devices of every pool that is complete, in
// the order of driver, pool, and name, and a description of every other
// pool. Only the slices of a pool's highest generation count, and
// spec.pool.resourceSliceCount says how many of those there are. The
// scheduler allocates nothing from an incomplete pool.
func completePools(published []resourceapi.ResourceSlice) (devices []device, incomplete []incompletePool) {
	type pool struct{ driver, name string }
	current := map[pool][]resourceapi.ResourceSlice{}
	for _, slice := range published {
		key := pool{slice.Spec.Driver, slice.Spec.Pool.Name}
		held := current[key]
		switch {
		case len(held) > 0 && slice.Spec.Pool.Generation < held[0].Spec.Pool.Generation:
			continue
		case len(held) > 0 && slice.Spec.Pool.Generation > held[0].Spec.Pool.Generation:
			held = nil
		}
		current[key] = append(held, slice)
	}
	for key, held := range current {
		if want := held[0].Spec.Pool.ResourceSliceCount; int64(len(held)) != want {
			incomplete = append(incomplete, incompletePool{driver: key.driver, description: fmt.Sprintf(
				"the pool %s of the driver %s has %d of its %d ResourceSlices", key.name, key.driver, len(held), want)})
			continue
		}
		for _, slice := range held {
			for _, published := range slice.Spec.Devices {
				node := ""
				if slice.Spec.NodeName != nil {
					node = *slice.Spec.NodeName
				}
				devices = append(devices, device{driver: key.driver, pool: key.name, node: node, Device: published})
			}
		}
	}
	slices.SortFunc(devices, func(a, b device) int { return cmp.Compare(a.String(), b.String()) })
	slices.SortFunc(incomplete, func(a, b incompletePool) int { return cmp.Compare(a.description, b.description) })
	return devices, incomplete
}

// find returns the Source that a class and a selector describe. Its
// class and selector are always the ones that were evaluated.
func (f *finder) find(ctx context.Context, want studio.SourceSelector) selection {
	if done, cached := f.found[want]; cached {
		return done
	}
	result := selection{SelectedSource: studio.SelectedSource{Class: want.Class, Selector: want.Selector}}
	var source audioSource
	source, result.problem = f.resolve(ctx, want)
	if result.problem == nil || result.problem.reason == reasonSourceNotReady {
		result.Source, result.Node = source.Metadata.Name, source.Status.Node
	}
	f.found[want] = result
	return result
}

func (f *finder) resolve(ctx context.Context, want studio.SourceSelector) (audioSource, *problem) {
	if f.sourceKindMissing {
		return audioSource{}, failed(reasonSourceKindMissing,
			"The cluster has no Source kind (%s), so install audio-operator: https://liken.sh/audio/docs/guides/install/", sourcesResource.GroupResource())
	}
	match, trouble := f.findDevice(ctx, want, audioDriver)
	if trouble != nil {
		return audioSource{}, trouble
	}
	name := match.sourceName()
	if name == "" {
		return audioSource{}, failed(reasonNotASource,
			"The class %q and the selector match %s, which isn't a Source", want.Class, describe([]device{match}))
	}
	source, exists := f.sources[name]
	if !exists {
		return audioSource{}, failed(reasonSourceNotFound, "The matching device is the Source %q, which doesn't exist", name)
	}
	if ready := source.ready(); ready.Status != conditions.True {
		return source, failed(reasonSourceNotReady, "The Source %q isn't ready: %s", name, cmp.Or(ready.Message, ready.Reason, "it gives no reason"))
	}
	return source, nil
}

// classGuides has the guide that creates a class for the devices of each
// driver.
var classGuides = map[string]string{
	audioDriver: "https://liken.sh/audio/docs/guides/install/",
	midiDriver:  "https://liken.sh/midi/docs/guides/claim-a-port/#create-the-device-class",
}

// findDevice returns the one device that a class and a selector describe.
// driver is the one that publishes the devices of this kind.
func (f *finder) findDevice(ctx context.Context, want studio.SourceSelector, driver string) (device, *problem) {
	class, exists := f.classes[want.Class]
	if !exists {
		return device{}, failed(reasonDeviceClassNotFound,
			"The DeviceClass %q doesn't exist, and the cluster's owner creates the classes that claims use: %s", want.Class, classGuides[driver])
	}
	matches, err := f.matches(ctx, class, want.Selector)
	if err != nil {
		return device{}, failed(reasonSelectorError,
			"The scheduler can't allocate a device for the class %q and its selector: %v", want.Class, err)
	}
	// An unplugged MIDI port stays in the slice only for the claim that
	// holds it, also after the instrument moved to another USB port.
	matches = slices.DeleteFunc(matches, device.disconnected)
	if len(matches) > 1 {
		return device{}, failed(reasonSeveralMatches,
			"The class %q and the selector match %d devices and must match one: %s", want.Class, len(matches), describe(matches))
	}
	if missing := f.incompleteFor(matches, driver); len(missing) > 0 {
		// A slice that is missing can have another match, so neither one
		// match nor none is certain.
		return device{}, incomplete(missing)
	}
	if len(matches) == 0 {
		return device{}, failed(reasonNoMatch, "The class %q and the selector match no device", want.Class)
	}
	return matches[0], nil
}

func incomplete(missing []string) *problem {
	return &problem{status: conditions.Unknown, reason: reasonPoolIncomplete, message: fmt.Sprintf(
		"The operator can't tell which devices match until every pool is complete, and %s", list(missing))}
}

// incompleteFor describes the incomplete pools that can have another
// match for a selector that has these matches. A device of the wanted
// kind comes only from its driver, and a selector that matches a device
// of another driver can match more of that driver's. A pool of any other
// driver doesn't matter, and one that stays incomplete would otherwise
// keep every Studio from being ready.
func (f *finder) incompleteFor(matches []device, driver string) []string {
	var descriptions []string
	for _, pool := range f.incomplete {
		if pool.driver == driver || slices.ContainsFunc(matches, func(d device) bool { return d.driver == pool.driver }) {
			descriptions = append(descriptions, pool.description)
		}
	}
	return descriptions
}

// matches returns each device that the class and the selector both
// select. A tainted device counts, although the scheduler doesn't
// allocate one: two interfaces that match are ambiguous even while one
// of them is unplugged. An expression that fails on any device is an
// error, because the scheduler abandons the whole allocation on one.
func (f *finder) matches(ctx context.Context, class resourceapi.DeviceClass, selector string) ([]device, error) {
	type rule struct {
		what     string
		compiled cel.CompilationResult
	}
	// The class comes first, so a selector isn't evaluated on a device
	// that the class excludes. A selector can rely on that, for example to
	// read an attribute that only the class's devices have.
	var rules []rule
	add := func(what, expression string) error {
		compiled := f.compiled.compile(expression)
		if compiled.Error != nil {
			return fmt.Errorf("%s doesn't compile: %w", what, compiled.Error)
		}
		rules = append(rules, rule{what, compiled})
		return nil
	}
	for index, selector := range class.Spec.Selectors {
		if selector.CEL == nil {
			return nil, fmt.Errorf("spec.selectors[%d] of the DeviceClass has no CEL expression", index)
		}
		if err := add(fmt.Sprintf("spec.selectors[%d] of the DeviceClass", index), selector.CEL.Expression); err != nil {
			return nil, err
		}
	}
	if err := add("the selector", selector); err != nil {
		return nil, err
	}
	// The API server refuses a ResourceClaim whose selector has a higher
	// estimate, although the scheduler could evaluate it. It accepted the
	// expressions of the DeviceClass already.
	if cost := rules[len(rules)-1].compiled.MaxCost; cost > resourceapi.CELSelectorExpressionMaxCost {
		return nil, fmt.Errorf("the selector has an estimated cost of %d, and the API server accepts at most %d in a ResourceClaim", cost, resourceapi.CELSelectorExpressionMaxCost)
	}

	var matched []device
	for _, d := range f.devices {
		selected := true
		for _, rule := range rules {
			result, _, err := rule.compiled.DeviceMatches(ctx, cel.Device{
				Driver: d.driver, Attributes: d.Attributes, Capacity: d.Capacity, AllowMultipleAllocations: d.AllowMultipleAllocations,
			})
			if err != nil {
				return nil, fmt.Errorf("%s fails on the device %s: %w", rule.what, d, cel.EnhanceRuntimeError(err))
			}
			if selected = result; !selected {
				break
			}
		}
		if selected {
			matched = append(matched, d)
		}
	}
	return matched, nil
}

// describedDevices is how many devices a message lists. A selector such
// as `true` can match every device of a cluster.
const describedDevices = 8

// describe lists devices for a message, by the name of the Source for a
// Source and by driver, pool, and device for any other device.
func describe(devices []device) string {
	var names []string
	for _, d := range devices[:min(len(devices), describedDevices)] {
		if name := d.sourceName(); name != "" {
			names = append(names, "the Source "+name)
		} else {
			names = append(names, "the device "+d.String())
		}
	}
	if more := len(devices) - len(names); more > 0 {
		names = append(names, fmt.Sprintf("and %d more", more))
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
