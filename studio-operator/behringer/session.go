package behringer

import (
	"context"
	"fmt"
	"net"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/studio-operator/mixer"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// The mixer sends changes for 10 seconds after each subscribe and
// doesn't acknowledge it. A renewal every 4 seconds keeps the
// subscription through one lost packet. Each renewal comes with an
// identify, whose reply is the only sign that the mixer is still there.
const (
	renewInterval = 4 * time.Second

	// unansweredLimit is how many identify queries in a row go
	// unanswered before the session ends. Wi-Fi can lose one or two.
	unansweredLimit = 3
)

// UDP can lose a query or its reply, so the session sends an unanswered
// one again. The wait starts at firstRetry and doubles up to maxRetry. It
// never stops, because no event would follow to start it again.
//
// A read is complete after settleAttempts even when settings are
// missing, so one that this mixer never answers doesn't hide the others.
// The session reads every setting again after each rereadInterval. This
// covers a change that never arrived: the network lost its datagram, or
// it lost the /xremote renewals and the subscription lapsed for a few
// seconds. The mixer sends each change once and reports no gap, so no
// event tells the driver to look again.
const rereadInterval = 10 * time.Minute

const (
	firstRetry     = time.Second
	maxRetry       = time.Minute
	settleAttempts = 3
)

// session is one connection to the mixer. All of its methods run on the
// goroutine of run.
type session struct {
	client *Client
	conn   net.Conn

	// identity is nil until the mixer first answers.
	identity *identity
	model    model

	// unanswered counts the identify queries since the last reply.
	unanswered int

	// wanted has every setting that the session reads, in the order of
	// the queries, and unread the ones whose reply is due. The last reply
	// of each setting is in values, or in faults when it was wrong. A
	// timed read keeps it there until the next one arrives.
	wanted []query
	unread map[query]bool
	values map[query]value
	faults map[query]error

	// attempts counts how often the current read has sent its unread
	// queries, and retry fires when it is time for the next.
	attempts int
	retry    *time.Timer
	complete bool
}

// run reads the mixer and then follows its changes. It returns the
// reason when the mixer stops answering, and closes the connection.
func (s *session) run(ctx context.Context) error {
	packets, failed := make(chan []byte), make(chan error, 1)
	stopped := make(chan struct{})
	go s.receive(packets, failed, stopped)
	defer func() {
		_ = s.conn.Close()
		// The receiver is blocked in a read, which the close ends, or in
		// a send to packets, which the close of stopped ends.
		close(stopped)
		<-failed
	}()

	s.retry = time.NewTimer(maxRetry)
	s.retry.Stop()
	defer s.retry.Stop()
	renew := time.NewTicker(renewInterval)
	defer renew.Stop()

	reread := time.NewTicker(rereadInterval)
	defer reread.Stop()

	err := s.identify()
	for err == nil {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case packet := <-packets:
			err = s.handle(packet)
		case err = <-failed:
			// Put the error back for the deferred receive.
			failed <- err
			err = fmt.Errorf("reading from %s: %w", s.client.address, cause(err))
		case <-renew.C:
			err = s.renew()
		case <-reread.C:
			err = s.readAgain()
		case <-s.retry.C:
			err = s.askAgain()
		}
	}
	return err
}

// receive passes each packet to run until a read fails. It always ends
// with one error on failed, so run can wait for it.
func (s *session) receive(packets chan<- []byte, failed chan<- error, stopped <-chan struct{}) {
	// A UDP read returns one datagram and drops what doesn't fit. Every
	// reply that the session asks for is far smaller than this.
	buffer := make([]byte, 8192)
	for {
		n, err := s.conn.Read(buffer)
		if err != nil {
			failed <- err
			return
		}
		select {
		case packets <- append([]byte(nil), buffer[:n]...):
		case <-stopped:
			failed <- net.ErrClosed
			return
		}
	}
}

// send writes one query. It is the only write to the connection.
func (s *session) send(q query) error {
	if _, err := s.conn.Write(encode(q)); err != nil {
		return fmt.Errorf("sending %s to %s: %w", q, s.client.address, cause(err))
	}
	return nil
}

func (s *session) identify() error {
	s.unanswered++
	return s.send(identify)
}

// renew keeps the subscription, and asks the mixer whether it is still
// there.
func (s *session) renew() error {
	if s.unanswered >= unansweredLimit {
		return fmt.Errorf("%s didn't answer %d %s queries in %s",
			s.client.address, unansweredLimit, identify, unansweredLimit*renewInterval)
	}
	// Only a few clients can subscribe at a time, so a mixer that the
	// driver can't read keeps its places for others.
	if len(s.wanted) > 0 {
		if err := s.send(subscribe); err != nil {
			return err
		}
	}
	return s.identify()
}

func (s *session) handle(packet []byte) error {
	m, err := decode(packet)
	q := query(m.address)
	if q == identify {
		return s.identified(m, err)
	}
	if !s.reads(q) {
		// The mixer sends a subscriber every setting that changes, such
		// as each fader.
		return nil
	}
	// The mixer sends a change in the same form as the reply to a query,
	// so the newest message for a setting is always the current one.
	delete(s.unread, q)
	delete(s.values, q)
	delete(s.faults, q)
	parsed := value{}
	if err != nil {
		err = fmt.Errorf("came in a packet that doesn't parse: %w", err)
	} else {
		parsed, err = parse(q, m.arguments)
	}
	if err != nil {
		s.faults[q] = err
	} else {
		s.values[q] = parsed
	}
	if len(s.unread) == 0 {
		s.retry.Stop()
		s.complete = true
	}
	s.publish()
	return nil
}

func (s *session) reads(q query) bool {
	_, isValue := s.values[q]
	return isValue || s.unread[q] || s.faults[q] != nil
}

// identified handles a reply to identify. It starts a read of every
// setting for the first reply, for another model or firmware, and for a
// reply that comes after a missed one. The mixer may have restarted
// since then, which ends the subscription and can change its settings,
// or the renewals may have been lost with the queries.
func (s *session) identified(m message, err error) error {
	missed := s.unanswered > 1
	s.unanswered = 0
	found := identity{}
	if err == nil {
		found, err = parseIdentity(m.arguments)
	}
	if err != nil {
		s.identity = &found
		s.stopReading()
		s.report(&mixer.Reading{Problems: []string{fmt.Sprintf("%s %v", identify, err)}})
		return nil
	}
	if s.identity != nil && *s.identity == found && !missed {
		return nil
	}
	s.identity = &found
	known := false
	if s.model, known = models[found.model]; !known {
		s.stopReading()
		s.report(&mixer.Reading{Model: found.model, Firmware: found.firmware})
		return nil
	}
	return s.startReading()
}

func (s *session) stopReading() {
	s.retry.Stop()
	s.wanted, s.unread, s.values, s.faults = nil, nil, nil, nil
}

// startReading subscribes before it asks for the settings. A setting
// that changes after its reply was sent then arrives as a change.
func (s *session) startReading() error {
	s.wanted = s.model.settings()
	s.unread, s.values, s.faults = map[query]bool{}, map[query]value{}, map[query]error{}
	s.complete = false
	if err := s.send(subscribe); err != nil {
		return err
	}
	return s.askAll()
}

// readAgain asks for every setting and keeps the values that the session
// has. So a reading that is published meanwhile lacks nothing, and a
// setting whose reply is lost keeps its value while the session asks
// again.
func (s *session) readAgain() error {
	if len(s.wanted) == 0 {
		return nil
	}
	return s.askAll()
}

func (s *session) askAll() error {
	for _, q := range s.wanted {
		s.unread[q] = true
	}
	s.attempts = 0
	return s.ask()
}

// ask sends the query of each unread setting.
func (s *session) ask() error {
	for _, q := range s.wanted {
		if s.unread[q] {
			if err := s.send(q); err != nil {
				return err
			}
		}
	}
	s.retry.Reset(min(firstRetry<<min(s.attempts, 10), maxRetry))
	s.attempts++
	return nil
}

func (s *session) askAgain() error {
	if s.attempts >= settleAttempts {
		s.complete = true
		s.publish()
	}
	return s.ask()
}

// publish reports the settings once the read is complete. Until then,
// the client keeps the reading of an earlier read, so a read after a
// missed reply doesn't empty the status for a moment.
func (s *session) publish() {
	if !s.complete {
		return
	}
	reading := &mixer.Reading{
		Model: s.identity.model, Firmware: s.identity.firmware, Supported: true,
		Behringer: &studio.BehringerStatus{},
	}
	for input := 1; input <= s.model.inputs; input++ {
		if name, known := s.values[inputName(input)]; known {
			reading.Inputs = append(reading.Inputs, studio.MixerInput{Number: input, Name: name.text})
		}
	}
	for channel := 1; channel <= s.model.usbChannels; channel++ {
		signal, hasSignal := s.values[usbSignal(channel)]
		tap, hasTap := s.values[usbTap(channel)]
		if !hasSignal && !hasTap {
			continue
		}
		usb := studio.USBChannel{Channel: channel, Signal: signal.text, Tap: tap.text}
		if hasSignal && signal.index < inputSignals {
			usb.Input = signal.index + 1
		}
		reading.Behringer.USB = append(reading.Behringer.USB, usb)
	}
	for _, q := range s.wanted {
		_, known := s.values[q]
		switch {
		case s.faults[q] != nil:
			reading.Problems = append(reading.Problems, fmt.Sprintf("%s %v", q, s.faults[q]))
		case !known:
			reading.Problems = append(reading.Problems, fmt.Sprintf("%s wasn't answered", q))
		}
	}
	s.report(reading)
}

func (s *session) report(reading *mixer.Reading) {
	s.client.publish(mixer.State{Reachable: conditions.True, Reading: reading})
}
