package behringer

// The mute of an input, the one setting of a mixer that this package
// changes. A client asks for it with Client.Mute, and the session sends it,
// so the mixer has one connection.
//
// No error here has the address of the switch. The reason why a session ends
// is in the status and in an Event, and a mute can come from a key that
// somebody pressed while they typed a password.

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/studio-operator/mixer"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const (
	// muteLimit is how long the mixer has to report the state that a mute
	// asks for.
	muteLimit = 2 * time.Second

	// muteRetry is the wait before the session asks for the state again,
	// because UDP can lose the question or its answer. The session never
	// sends the mute itself again. Somebody can have pressed the button on
	// the mixer in the meantime.
	muteRetry = 600 * time.Millisecond
)

// muteMessage returns the packet that mutes an input or ends its mute, and
// the query for the state of the same switch. No other function makes a
// packet that changes a setting. input is a key of studio.MixerCommands.Mute.
// The switch says whether the input is on, so 0 is muted.
func muteMessage(m model, input string, muted bool) (query, []byte, error) {
	on := auxOn
	if input != studio.AuxInputKey {
		number, err := strconv.Atoi(input)
		if err != nil || strconv.Itoa(number) != input || number < 1 || number > m.inputs {
			return "", nil, mixer.ErrUnknownInput
		}
		on = inputOn(number)
	}
	if m.inputs == 0 {
		// The driver doesn't know the model.
		return "", nil, mixer.ErrUnknownInput
	}
	position := byte(1)
	if muted {
		position = 0
	}
	return on, slices.Concat(padded(string(on)), padded(",i"), []byte{0, 0, 0, position}), nil
}

// muteRequest is a call of Client.Mute on its way through the session.
type muteRequest struct {
	// ctx ends when the caller no longer waits.
	ctx   context.Context
	input string
	muted bool

	// answered is true once the mixer has reported the switch, in either
	// position.
	answered atomic.Bool
	// done gets the result. It has room for one, so the session never waits
	// for the caller.
	done chan error
}

// Mute implements mixer.Driver.
func (c *Client) Mute(ctx context.Context, input string, muted bool) error {
	if c.State().Reachable != conditions.True {
		return mixer.ErrUnreachable
	}
	limited, cancel := context.WithTimeout(ctx, muteLimit)
	defer cancel()
	request := &muteRequest{ctx: limited, input: input, muted: muted, done: make(chan error, 1)}
	select {
	case c.muting <- request:
	case <-limited.Done():
	}
	select {
	case err := <-request.done:
		return err
	case <-limited.Done():
	}
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case request.answered.Load():
		return mixer.ErrNotConfirmed
	}
	return mixer.ErrUnreachable
}

// mute sends one mute and asks for the state of its switch. The mixer sends
// the change to its subscribers, but the subscription can have lapsed, and a
// mixer may send nothing when the input was in that state already.
func (s *session) mute(request *muteRequest) error {
	if request.ctx.Err() != nil {
		return nil
	}
	found := model{}
	if len(s.wanted) > 0 {
		found = s.model
	}
	on, packet, err := muteMessage(found, request.input, request.muted)
	if err != nil {
		request.done <- err
		return nil
	}
	if len(s.mutes) == 0 {
		s.askMutes.Reset(muteRetry)
	}
	s.mutes[on] = request
	if err := s.writeMute(packet); err != nil {
		return err
	}
	return s.writeMute(encode(on))
}

func (s *session) writeMute(packet []byte) error {
	if _, err := s.conn.Write(packet); err != nil {
		return fmt.Errorf("sending to %s: %w", s.client.address, cause(err))
	}
	return nil
}

// askMutesAgain asks for each switch whose caller still waits.
func (s *session) askMutesAgain() error {
	for on, request := range s.mutes {
		if request.ctx.Err() != nil {
			delete(s.mutes, on)
			continue
		}
		if err := s.writeMute(encode(on)); err != nil {
			return err
		}
	}
	if len(s.mutes) > 0 {
		s.askMutes.Reset(muteRetry)
	}
	return nil
}

// confirmMute answers the mute of a switch whose position the mixer has
// reported. handle calls it after it published the position, so a caller that
// gets a confirmation finds the same state in Client.State.
func (s *session) confirmMute(q query, reported value) {
	request, waits := s.mutes[q]
	if !waits {
		return
	}
	request.answered.Store(true)
	if muted := reported.index == 0; muted == request.muted {
		request.done <- nil
		delete(s.mutes, q)
	}
}

// dropMutes answers every mute that waits when the session ends.
func (s *session) dropMutes() {
	s.askMutes.Stop()
	for on, request := range s.mutes {
		request.done <- mixer.ErrUnreachable
		delete(s.mutes, on)
	}
}
