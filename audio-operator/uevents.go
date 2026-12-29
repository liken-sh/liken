package main

// The kernel broadcasts every device change on a netlink socket of
// protocol NETLINK_KOBJECT_UEVENT. Each datagram is "action@devpath"
// followed by KEY=VALUE pairs, and each part ends with a NUL byte. A
// sound card that arrives or leaves sends one event on the sound
// subsystem for the card, and one for each of its control, PCM, and MIDI
// devices.
//
// The operator needs these because nothing else reports that a card
// left and returned. The container keeps its device nodes, and
// PipeWire's graph keeps showing the nodes of the card as running.
//
// The socket opens without an error and then receives nothing in two
// cases, so avoid both:
//
//   - A bind to group 2. Group 1 is the kernel's own broadcasts, and
//     group 2 is what udev sends again to libudev clients. A machine
//     with no udev sends nothing to group 2.
//   - A process outside the initial user namespace. The kernel sends
//     uevents only to that namespace. An unprivileged process in it can
//     receive group 1, because the kernel creates the uevent socket with
//     NL_CFG_F_NONROOT_RECV.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"

	"golang.org/x/sys/unix"
)

// soundEvent is a device of the sound subsystem that arrived or left, or
// a report that the socket lost datagrams. For a loss, Action is
// lostEventsAction and DevPath holds the socket error.
type soundEvent struct {
	Action  string
	DevPath string
}

// soundEventQueue is the capacity of the channel of listenForUevents.
const soundEventQueue = 16

var cardPathPattern = regexp.MustCompile(`/card\d+$`)

// notable reports whether the event gets a log line. The devices of a
// card arrive and leave with it, so only the card itself gets one.
func (e soundEvent) notable() bool {
	return e.Action == lostEventsAction || cardPathPattern.MatchString(e.DevPath)
}

var cardDevicePattern = regexp.MustCompile(`/sound/card(\d+)/`)

// arrivedCard returns the number of the card that a device arrived on.
// The event of the card itself doesn't count, because the kernel sends it
// before the card has a device that PipeWire can open.
func (e soundEvent) arrivedCard() (int, bool) {
	match := cardDevicePattern.FindStringSubmatch(e.DevPath)
	if e.Action != "add" || match == nil {
		return 0, false
	}
	card, err := strconv.Atoi(match[1])
	return card, err == nil
}

// parseUevent returns false for a datagram that does not start with
// "action@devpath", such as a libudev message.
func parseUevent(datagram []byte) (action, devpath string, values map[string]string, ok bool) {
	parts := bytes.Split(bytes.TrimRight(datagram, "\x00"), []byte{0})
	head, path, found := bytes.Cut(parts[0], []byte("@"))
	if !found {
		return "", "", nil, false
	}
	values = map[string]string{}
	for _, part := range parts[1:] {
		key, value, found := bytes.Cut(part, []byte("="))
		if found {
			values[string(key)] = string(value)
		}
	}
	return string(head), string(path), values, true
}

// soundEventFrom keeps only an arrival and a departure. The control
// device reports what changes on a card that stays (ctlevents.go).
func soundEventFrom(datagram []byte) (soundEvent, bool) {
	action, devpath, values, ok := parseUevent(datagram)
	if !ok || values["SUBSYSTEM"] != "sound" {
		return soundEvent{}, false
	}
	if action != "add" && action != "remove" {
		return soundEvent{}, false
	}
	return soundEvent{Action: action, DevPath: devpath}, true
}

// listenForUevents returns a channel that is closed when ctx ends.
// The reader waits in poll on the socket and on a cancel pipe, because
// closing a socket descriptor does not wake a thread that is blocked
// reading it. Closing the pipe's write end does.
func listenForUevents(ctx context.Context) (<-chan soundEvent, error) {
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK, unix.NETLINK_KOBJECT_UEVENT)
	if err != nil {
		return nil, fmt.Errorf("opening the uevent socket: %w", err)
	}
	if err := unix.Bind(fd, &unix.SockaddrNetlink{Family: unix.AF_NETLINK, Groups: 1}); err != nil {
		unix.Close(fd)
		return nil, fmt.Errorf("binding the uevent socket: %w", err)
	}
	var pipe [2]int
	if err := unix.Pipe2(pipe[:], unix.O_CLOEXEC|unix.O_NONBLOCK); err != nil {
		unix.Close(fd)
		return nil, fmt.Errorf("opening the cancel pipe: %w", err)
	}
	events := make(chan soundEvent, soundEventQueue)
	go func() {
		<-ctx.Done()
		unix.Close(pipe[1])
	}()
	go readUevents(fd, pipe[0], events)
	return events, nil
}

func readUevents(fd, cancelRead int, events chan<- soundEvent) {
	defer unix.Close(fd)
	defer unix.Close(cancelRead)
	defer close(events)

	buf := make([]byte, 64<<10)
	fds := []unix.PollFd{
		{Fd: int32(fd), Events: unix.POLLIN},
		{Fd: int32(cancelRead), Events: unix.POLLIN},
	}
	for {
		_, err := unix.Poll(fds, -1)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return
		}
		if fds[1].Revents != 0 {
			return
		}
		size, _, err := unix.Recvfrom(fd, buf, 0)
		if err != nil {
			// A lost datagram may have been a card that left, so the
			// loss wakes a pass now, not at the next event or the
			// backstop tick.
			if event, lost := lostUevents(err); lost {
				sendSoundEvent(events, event)
			}
			continue
		}
		if event, ok := soundEventFrom(buf[:size]); ok {
			sendSoundEvent(events, event)
		}
	}
}

const lostEventsAction = "lost events"

// lostUevents reports whether a receive error may have dropped
// datagrams. ENOBUFS means that the receive buffer overflowed and the
// kernel dropped datagrams. EAGAIN and EINTR drop nothing. Any other
// error counts as a loss, because poll reported the socket readable and
// the read returned no datagram.
func lostUevents(err error) (soundEvent, bool) {
	if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EINTR) {
		return soundEvent{}, false
	}
	return soundEvent{Action: lostEventsAction, DevPath: "reading the uevent socket: " + err.Error()}, true
}

// queuedEvents returns first and every event that is queued behind it. A
// full channel can have dropped events (sendSoundEvent), so it adds a
// report of the loss.
func queuedEvents(first soundEvent, events <-chan soundEvent) []soundEvent {
	burst := []soundEvent{first}
	for range len(events) {
		event, ok := <-events
		if !ok {
			break
		}
		burst = append(burst, event)
	}
	if len(burst) >= cap(events) {
		burst = append(burst, soundEvent{Action: lostEventsAction, DevPath: "the queue of sound events was full"})
	}
	return burst
}

// sendSoundEvent drops the event when the channel is full, because the
// reader must not wait for the loop. queuedEvents reports the loss.
func sendSoundEvent(events chan<- soundEvent, event soundEvent) {
	select {
	case events <- event:
	default:
	}
}
