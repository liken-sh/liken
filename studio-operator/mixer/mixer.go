// Package mixer defines Driver, the interface between the operator and
// each protocol driver, such as behringer. A driver imports this
// package and never the operator.
package mixer

import (
	"context"
	"reflect"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// Driver reads one mixer over the network. The interface has no method
// that changes the mixer, because someone may be playing through it, and
// a setting that the operator changed would undo theirs.
type Driver interface {
	// Run keeps one connection to the mixer open until ctx ends, and
	// connects again after the mixer stops answering. The connection is
	// closed when Run returns. Run calls the function that the driver
	// was built with each time State changes.
	Run(ctx context.Context)

	// State returns the last state that the driver published. It is safe
	// to call while Run runs, and the caller must not change what it
	// points to.
	State() State
}

// State is what a driver knows about its mixer.
type State struct {
	// Reachable is Unknown until the mixer first answers or the driver
	// first gives up.
	Reachable conditions.Status

	// Failure says why Reachable is False.
	Failure string

	// Reading is nil until the driver has read the mixer. While the
	// mixer is unreachable, Reading keeps the last one.
	Reading *Reading
}

// Equal reports whether two states have the same content.
func (s State) Equal(other State) bool { return reflect.DeepEqual(s, other) }

// Reading is one full read of a mixer, with every change that the mixer
// has reported since.
type Reading struct {
	Model    string
	Firmware string

	// Supported is false for a model that the driver doesn't know, whose
	// settings it doesn't read.
	Supported bool

	Inputs []studio.MixerInput

	// Behringer has the facts that only the behringer driver reads.
	Behringer *studio.BehringerStatus

	// Problems has a phrase for each value that the mixer didn't report
	// or that the driver couldn't parse. The fields above leave that
	// value out.
	Problems []string
}
