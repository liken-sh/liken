package sequencer

import (
	"context"
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Connection carries what the port From sends to the port To. The
// kernel calls it a subscription. It lasts until something removes it or
// one of its ports goes, and not only as long as the program that made
// it.
type Connection struct {
	From Address
	To   Address
}

func (c Connection) String() string {
	return c.From.String() + " to " + c.To.String()
}

// Connections lists every connection between the ports that Ports lists.
// It leaves out this client's announcements, Silence, and SysEx.
//
// The kernel has no snapshot of them. A connection that comes or goes
// during the listing can be missed or still be there, and it's then a
// change that wakes Changes. When a client exits, the kernel announces
// each port before it clears the port's connections, so one to a port
// that's gone can show up until the client's own exit is announced.
func (s *Sequencer) Connections(ctx context.Context) ([]Connection, error) {
	ports, err := s.Ports(ctx)
	if err != nil {
		return nil, err
	}
	var connections []Connection
	for _, port := range ports {
		for index := int32(0); ; index++ {
			if err := ctx.Err(); err != nil {
				return nil, fmt.Errorf("listing the MIDI connections: %w", err)
			}
			query := querySubs{root: port.Address, kind: querySubsRead, index: index}
			err := s.device.ioctl(ioctlQuerySubs, unsafe.Pointer(&query))
			if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENXIO) {
				break
			}
			if err != nil {
				return nil, fmt.Errorf("listing the MIDI connections from %s: %w", port.Address, err)
			}
			if query.address.Client == s.own.Client {
				continue
			}
			connections = append(connections, Connection{From: port.Address, To: query.address})
		}
	}
	return connections, nil
}

// Connect makes a connection. One that already exists is success. The
// error is ErrBusy, ErrPortGone, or ErrNotPermitted when the kernel's
// reason was one of these.
//
// The first connection to or from a hardware port opens its raw MIDI,
// and that's where ErrBusy comes from.
func (s *Sequencer) Connect(from, to Address) error {
	if err := s.subscribe(from, to); err != nil {
		return fmt.Errorf("connecting MIDI port %s to %s: %w", from, to, err)
	}
	return nil
}

// Disconnect removes a connection, whoever made it. The kernel asks only
// whether the two ports allow connections by others
// (snd_seq_ioctl_unsubscribe_port). A connection that doesn't exist is
// success, and so is one whose port is gone.
//
// The end of a hardware port's last connection waits until the port has
// sent what it still holds, for up to 10 seconds.
func (s *Sequencer) Disconnect(from, to Address) error {
	if err := s.unsubscribe(from, to); err != nil {
		return fmt.Errorf("disconnecting MIDI port %s from %s: %w", from, to, err)
	}
	return nil
}

func (s *Sequencer) subscribe(from, to Address) error {
	request := portSubscribe{sender: from, destination: to}
	err := s.device.ioctl(ioctlSubscribe, unsafe.Pointer(&request))
	// The kernel answers EBUSY both for a connection that exists and for a
	// port that another connection holds alone.
	if errors.Is(err, unix.EBUSY) && s.subscribed(from, to) {
		return nil
	}
	return subscribeError(err)
}

func (s *Sequencer) unsubscribe(from, to Address) error {
	request := portSubscribe{sender: from, destination: to}
	return unsubscribeError(s.device.ioctl(ioctlUnsubscribe, unsafe.Pointer(&request)))
}

func (s *Sequencer) subscribed(from, to Address) bool {
	request := portSubscribe{sender: from, destination: to}
	return s.device.ioctl(ioctlGetSubscription, unsafe.Pointer(&request)) == nil
}
