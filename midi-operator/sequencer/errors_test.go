package sequencer

import (
	"errors"
	"testing"

	"golang.org/x/sys/unix"
)

func TestKernelErrorsBecomeTypedErrors(t *testing.T) {
	cases := []struct {
		name string
		got  error
		want error
	}{
		{"subscribe: raw MIDI open elsewhere", subscribeError(unix.EAGAIN), ErrBusy},
		{"subscribe: exclusive connection", subscribeError(unix.EBUSY), ErrBusy},
		{"subscribe: no such port", subscribeError(unix.EINVAL), ErrPortGone},
		{"subscribe: device unplugged", subscribeError(unix.ENODEV), ErrPortGone},
		{"subscribe: raw MIDI unregistered", subscribeError(unix.ENXIO), ErrPortGone},
		{"subscribe: wrong direction", subscribeError(unix.EPERM), ErrNotPermitted},
		{"subscribe: anything else", subscribeError(unix.ENOMEM), unix.ENOMEM},
		{"subscribe: the kernel's reason stays", subscribeError(unix.EAGAIN), unix.EAGAIN},
		{"unsubscribe: no such connection", unsubscribeError(unix.ENOENT), nil},
		{"unsubscribe: no such port", unsubscribeError(unix.ENXIO), nil},
		{"unsubscribe: a port of its own", unsubscribeError(unix.EPERM), ErrNotPermitted},
		{"unsubscribe: anything else", unsubscribeError(unix.EFAULT), unix.EFAULT},
		{"deliver: no such port", deliverError(unix.ENOENT), ErrPortGone},
		{"deliver: raw MIDI closed", deliverError(unix.ENODEV), ErrPortGone},
		{"deliver: wrong direction", deliverError(unix.EPERM), ErrNotPermitted},
		{"deliver: receiver full", deliverError(unix.EAGAIN), unix.EAGAIN},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if !errors.Is(c.got, c.want) {
				t.Errorf("got %v, want %v", c.got, c.want)
			}
		})
	}
}
