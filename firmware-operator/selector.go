package main

// spec.selector is a CEL expression with the variables of a DeviceClass
// selector. The operator compiles it with the CEL environment of the
// k8s.io/dynamic-resource-allocation module, which the scheduler also
// uses, so a selector matches the same devices in a Firmware as in a
// DeviceClass.

import (
	"context"

	"k8s.io/dynamic-resource-allocation/cel"
)

// selectors caches compiled selectors by expression text, because every
// pass evaluates every Firmware and compiling costs much more than
// evaluating.
type selectors struct {
	compiled map[string]cel.CompilationResult
}

func newSelectors() *selectors {
	return &selectors{compiled: map[string]cel.CompilationResult{}}
}

// compile caches a failed compile too, and returns its error each time.
func (s *selectors) compile(expression string) (cel.CompilationResult, error) {
	result, cached := s.compiled[expression]
	if !cached {
		result = cel.GetCompiler(cel.Features{}).CompileCELExpression(expression, cel.Options{})
		s.compiled[expression] = result
	}
	if result.Error != nil {
		return result, result.Error
	}
	return result, nil
}

func (s *selectors) forget(inUse map[string]bool) {
	for expression := range s.compiled {
		if !inUse[expression] {
			delete(s.compiled, expression)
		}
	}
}

// matches returns an error when the evaluation fails, as it does for a
// selector that reads an attribute the device lacks without has().
func matches(ctx context.Context, selector cel.CompilationResult, d device) (bool, error) {
	matched, _, err := selector.DeviceMatches(ctx, cel.Device{Driver: driverName, Attributes: d.attributes})
	return matched, err
}
