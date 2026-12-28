// Package mixer defines Driver, the interface between the operator and
// each protocol driver, such as behringer. A driver imports this
// package and never the operator.
package mixer

import (
	"context"
	"errors"
	"reflect"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// Driver reads one mixer over the network. Mute is the only method that
// changes the mixer. Someone may be playing through it, and any other
// setting that the operator changed would undo theirs.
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

	// Mute mutes an input, or ends its mute, and waits until the mixer
	// reports the state that the caller asked for. input is a key of
	// studio.MixerCommands.Mute. Mute sends the change at most once, and
	// never after it has returned. It is safe to call while Run runs, from
	// several goroutines.
	//
	// The error is ErrUnreachable, ErrNotConfirmed, or ErrUnknownInput, or
	// the one of ctx. None of them says which input it was, because a mute
	// can come from a key that somebody pressed while they typed a password.
	Mute(ctx context.Context, input string, muted bool) error
}

// The errors of Driver.Mute.
var (
	// ErrUnreachable means that the mixer didn't answer.
	ErrUnreachable = errors.New("the mixer didn't answer")

	// ErrNotConfirmed means that the mixer answered with the other state.
	ErrNotConfirmed = errors.New("the mixer didn't report the new state")

	// ErrUnknownInput means that nothing was sent, because the mixer has no
	// such input or the driver doesn't know its model.
	ErrUnknownInput = errors.New("the mixer has no such input")
)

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
