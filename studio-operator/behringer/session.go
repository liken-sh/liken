package behringer

import (
	"context"
	"fmt"
	"net"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/studio-operator/mixer"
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

	// moving has the newest value of each control that somebody is
	// moving, and values still has the one from before.
	moving *moving

	// mutes has the newest mute of each input that the mixer hasn't
	// confirmed, by the switch that it changes. askMutes fires when it is
	// time to ask for those switches again.
	mutes    map[query]*muteRequest
	askMutes *time.Timer

	// attempts counts how often the current read has sent its unread
	// queries, and retry fires when it is time for the next.
	attempts int
	retry    *time.Timer
	complete bool
}

// run reads the mixer and then follows its changes. It returns the
// reason when the mixer stops answering, and closes the connection.
func (s *session) run(ctx context.Context) error {
	incoming := receive(s.conn)
	defer incoming.stop()

	s.retry = time.NewTimer(maxRetry)
	s.retry.Stop()
	defer s.retry.Stop()
	s.moving = newMoving()
	defer s.moving.clear()
	s.mutes, s.askMutes = map[query]*muteRequest{}, time.NewTimer(muteRetry)
	s.askMutes.Stop()
	defer s.dropMutes()
	renew := time.NewTicker(renewInterval)
	defer renew.Stop()

	reread := time.NewTicker(rereadInterval)
	defer reread.Stop()

	err := s.identify()
	for err == nil {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case packet := <-incoming.packets:
			err = s.handle(packet)
		case err = <-incoming.failed:
			err = fmt.Errorf("reading from %s: %w", s.client.address, cause(err))
		case <-renew.C:
			err = s.renew()
		case <-reread.C:
			err = s.readAgain()
		case <-s.retry.C:
			err = s.askAgain()
		case request := <-s.client.muting:
			err = s.mute(request)
		case <-s.askMutes.C:
			err = s.askMutesAgain()
		case <-s.moving.timer.C:
			for q, rested := range s.moving.rested() {
				s.values[q] = rested
			}
			s.publish()
		}
	}
	return err
}

// send writes one query. Only mute writes anything else to the connection.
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
		// as each pan and each equalizer.
		return nil
	}
	// The mixer sends a change in the same form as the reply to a query,
	// so the newest message for a setting is always the current one.
	parsed := value{}
	if err != nil {
		err = fmt.Errorf("came in a packet that doesn't parse: %w", err)
	} else {
		parsed, err = parse(q, m.arguments)
	}
	parses := err == nil
	last, known := s.values[q]
	delete(s.unread, q)
	delete(s.faults, q)
	s.moving.forget(q)
	switch {
	case err != nil:
		delete(s.values, q)
		s.faults[q] = err
	case q.isMoved() && known && parsed != last:
		s.moving.set(q, parsed)
	default:
		s.values[q] = parsed
	}
	if len(s.unread) == 0 {
		s.retry.Stop()
		s.complete = true
	}
	s.publish()
	if parses {
		s.confirmMute(q, parsed)
	}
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
	s.moving.clear()
	s.wanted, s.unread, s.values, s.faults = nil, nil, nil, nil
}

// startReading subscribes before it asks for the settings. A setting
// that changes after its reply was sent then arrives as a change.
func (s *session) startReading() error {
	s.wanted = s.model.settings()
	s.unread, s.values, s.faults = map[query]bool{}, map[query]value{}, map[query]error{}
	s.moving.clear()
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
	if s.complete {
		s.report(s.compose())
	}
}

func (s *session) report(reading *mixer.Reading) {
	s.client.publish(mixer.State{Reachable: conditions.True, Reading: reading})
}
