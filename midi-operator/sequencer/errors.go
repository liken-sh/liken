package sequencer

import (
	"errors"
	"fmt"

	"golang.org/x/sys/unix"
)

var (
	// ErrBusy means that another program has the raw MIDI of one of the
	// two ports open, or that one of them has an exclusive connection. The
	// kernel gives each direction of a raw MIDI port to one opener.
	ErrBusy = errors.New("the port is in use")

	// ErrPortGone means that a port, or its client, is no longer there.
	ErrPortGone = errors.New("the port is gone")

	// ErrNotPermitted means that a port doesn't take connections in the
	// direction asked for, or doesn't let another program connect it.
	ErrNotPermitted = errors.New("the port does not allow the connection")
)

// subscribeError turns what the kernel answered to a new subscription
// into this package's errors.
//
//   - EINVAL is snd_seq_ioctl_subscribe_port's answer for a client or a
//     port that isn't there.
//   - EAGAIN comes from assign_substream in rawmidi.c, when the raw MIDI
//     is already open.
//   - ENODEV and ENXIO come from the same place, for a device on its way
//     out.
//   - EBUSY is an exclusive connection. Connect has already set aside the
//     other meaning, a connection that exists.
func subscribeError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, unix.EBUSY), errors.Is(err, unix.EAGAIN):
		return fmt.Errorf("%w: %w", ErrBusy, err)
	case errors.Is(err, unix.EINVAL), errors.Is(err, unix.ENODEV), errors.Is(err, unix.ENXIO):
		return fmt.Errorf("%w: %w", ErrPortGone, err)
	case errors.Is(err, unix.EPERM):
		return fmt.Errorf("%w: %w", ErrNotPermitted, err)
	}
	return err
}

// unsubscribeError does the same for the end of a subscription. ENOENT
// means that there's no such connection, and ENXIO that one of the ports
// is gone, which took the connection with it. Both are what the caller
// asked for.
func unsubscribeError(err error) error {
	switch {
	case errors.Is(err, unix.ENOENT), errors.Is(err, unix.ENXIO):
		return nil
	case errors.Is(err, unix.EPERM):
		return fmt.Errorf("%w: %w", ErrNotPermitted, err)
	}
	return err
}

// deliverError does the same for an event sent straight to a port.
// _snd_seq_deliver_single_event answers ENOENT when the port isn't
// there, and event_process_midi answers ENODEV when its raw MIDI has
// closed.
func deliverError(err error) error {
	switch {
	case errors.Is(err, unix.ENOENT), errors.Is(err, unix.ENODEV):
		return fmt.Errorf("%w: %w", ErrPortGone, err)
	case errors.Is(err, unix.EPERM):
		return fmt.Errorf("%w: %w", ErrNotPermitted, err)
	}
	return err
}
