package main

// A move of a dome, a mount, or a dust cap. The operator sends a move
// once. A move that stops short may have been stopped by a person, with a
// hand or a ladder in the roof, so nothing sends that device another
// move until a person says so (movestops.go).
//
// The rule must hold across a restart of the operator. So before the
// operator sends the change, it records `moved` in the action's record
// and waits until the API server has it. An operator that stops between
// the two leaves a record that says that the move may have started, and
// the next operator reads the device and never sends the change again.
// Only a refusal takes `moved` back: the driver replied with Alert and
// was never Busy, as it does when a park lock is in force.
//
// A move that closes or parks does not wait for the API server for longer
// than closeStoreWait. With the API server away, the operator exits about
// 15 seconds after it last renewed its Lease (kubernetes/election), so a
// longer wait would leave the roof open in the rain. The price is that
// the rule has one gap: when a person stops such a move, and the operator
// ends before the API server has `moved`, the next operator can send the
// park or the close once more. An open roof in the rain is certain damage,
// and that gap needs an outage, a person, and a few seconds to meet.
//
// A lost connection is not the end of a move. The operator waits for the
// driver to return, and reads whether the device is still on its way, at
// its target, or neither.
//
// The operator never sends a change while the device moves. libindi's
// telescope aborts a park that receives another TELESCOPE_PARK, and
// leaves the mount where it is.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/liken-sh/liken/observatory-operator/indi"
	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// moves reports whether the action moves the device. A flat panel's
// state is a light.
func (a action) moves(kind observatory.Kind) bool {
	return a.State != "" && kind != observatory.FlatPanelKind
}

// closeStoreWait limits how long a move that closes or parks waits for
// the API server to have `moved`.
const closeStoreWait = 5 * time.Second

// moveLog connects a move to the record of its action.
type moveLog struct {
	// closes is true for a move that leaves the equipment closed or parked.
	closes bool
	// sent is true while the change may have reached the driver and the
	// device is not known to be at the target.
	sent bool
	// resumed is true when the record of an earlier operator process says
	// that the move may have started.
	resumed bool
	// stored is true once the API server has `moved` for this action.
	stored bool
	// property is the one that the action moves now: a dome has its own
	// park, and then its shutter.
	property string
	// unreachable is true when the action found no device to act on, and
	// the session may have left the device open, unparked, or cold.
	unreachable bool
	// cooling is true once the camera can have got a setpoint from this
	// action, or from the same action in an earlier operator process.
	cooling bool
	// cools records that the camera is about to get a setpoint, and
	// returns when the API server has it. The caller sends nothing before.
	cools func(ctx context.Context) error
	// changed is true once the operator watched the device move.
	changed bool
	// store records `moved` and what the device does, and returns when
	// the API server has both.
	store func(ctx context.Context, doing string) error
	// earlier is the action's record from before this run of it. When an
	// operator restart interrupted the action, it says what was sent.
	earlier observatory.ActionRun
	// takeBack removes `moved` when the operator did not send the change.
	takeBack func()
	// opens is true for a move that waits while something must keep the
	// device closed (heldClosed).
	opens bool
	// watch has the action's deadline and ends when the operator stops.
	// It does not end with the run: a canceled run watches a move that
	// started to its end, because only then does anybody know whether
	// the device stopped short.
	watch context.Context
	// run is the run's own context. When it is canceled during a move,
	// left closes, and the run's caller goes on without it.
	run  context.Context
	left *leaving
	// turn is the run's turn with the action's deadline. A closing trigger
	// ends it. A resumed action comes to the move with watch, and once its
	// move has ended, the next one waits with turn: a shutter that must not
	// open would otherwise keep the closing trigger waiting.
	turn context.Context
	// action is the action that moves the device.
	action action
	// change is the last change that was sent, or nil.
	change *sentChange
	// again is true when the change must be sent once more, because its
	// driver ended before it answered (neverBegan). The record then gets the
	// time of the next send first.
	again bool
}

// unanswered reports whether the driver never answered the change. The
// machine of a mount can lose its power just before the rain, and TCP
// shows that only minutes later. libindi's drivers answer a move with Busy
// as soon as it starts, so a move without an answer has not started as far
// as anybody can tell. The answer can also be lost with the machine, so a
// mount that did begin to move, and that somebody stopped by hand, can
// move once more when its driver reports the old position (plan 24).
func (m *moveLog) unanswered() (unanswered, waiting bool) {
	if !m.sent || m.change == nil {
		return false, false
	}
	return m.change.client.Unanswered(m.change.sent)
}

// short returns the error of a move that ended out of sight: a
// stoppedShort, unless the driver never answered the change.
func (m *moveLog) short(why string) error {
	if unanswered, _ := m.unanswered(); unanswered {
		return errors.New(why + neverAnswered)
	}
	return stoppedShort{why}
}

// leaving tells the caller of a run that the run was canceled while its
// device moves. The run keeps the resource until the move ends, so the
// next run of the resource waits for that, and other resources do not.
type leaving struct {
	once sync.Once
	c    chan struct{}
}

func newLeaving() *leaving { return &leaving{c: make(chan struct{})} }

// flying makes a canceled run leave its caller. The returned function
// ends that.
func (m *moveLog) flying() (landed func() bool) {
	return context.AfterFunc(m.run, func() { m.left.once.Do(func() { close(m.left.c) }) })
}

// stoppedShort is the error of a move that started and ended anywhere
// but at its target, or whose end nobody saw.
type stoppedShort struct{ why string }

func (e stoppedShort) Error() string { return e.why }

// waitsForAnswer reports whether the driver can still answer the change.
func (m *moveLog) waitsForAnswer() bool {
	_, waiting := m.unanswered()
	return waiting
}

// neverBegan reports whether the driver ended before it answered the
// change, and the device now reports the position that it had before, and
// no fault. The change can then be sent again.
func (m *moveLog) neverBegan(p indi.Property) bool {
	unanswered, waiting := m.unanswered()
	return unanswered && !waiting && p.State != indi.Alert && slices.Equal(p.On(), m.change.was)
}

// moveTo carries out the state action of a device that moves.
func (o *operator) moveTo(ctx context.Context, c procCall, h handle, a action, report func(string)) (summary string, err error) {
	target := interfaces[h.d.kind].states[a.State]
	if h.d.kind == observatory.DomeKind && !c.move.resumed {
		if a.leavesSafe() {
			if err := o.awaitMounts(ctx, c, h.d, report); err != nil {
				return "", err
			}
		}
		if err := o.judgeShutter(ctx, c, h); err != nil {
			return "", err
		}
	}
	if h.d.kind == observatory.DomeKind && a.leavesSafe() {
		defer func() {
			if err == nil && c.move.changed {
				summary += o.closedOver(o.snapshot(), c.res.observatory)
			}
		}()
	}
	h, err = o.move(c, h, target, report)
	if err != nil {
		return "", err
	}
	summary = "found " + h.String() + " " + target.found
	if c.move.changed {
		summary = target.did + " " + h.String()
	}
	if h.d.kind != observatory.DomeKind {
		return summary, nil
	}
	// The driver applies DOME_SHUTTER_PARK_POLICY only when the park
	// state changes, so a dome that starts unparked with its shutter
	// closed stays closed after an unpark. A dome with no DOME_SHUTTER,
	// such as a roll-off roof, has no shutter to move.
	shutter := shutterTargets[a.State]
	if _, ok := h.client().Property(h.name, shutter.property); !ok {
		return summary, nil
	}
	before := c.move.changed
	c.move.changed = false
	// One `moved` covers both moves, so the shutter's own send waits
	// until the record says that the shutter moves.
	c.move.stored = false
	// The shutter's turn had not come when this process watched the
	// dome's own move to its end, or when the record says that the dome
	// itself moved last.
	c.move.sent = c.move.resumed && !before && shutterMayHaveMoved(c.move.earlier, h, target)
	_, err = o.move(c, h, shutter, report)
	followed := c.move.changed
	c.move.changed = before || followed
	if err != nil || !followed {
		return summary, err
	}
	return summary + " and " + shutter.did, nil
}

// judgeShutter returns stoppedShort when an earlier operator process may
// have moved the dome's shutter, and the shutter stopped on the way. The
// check comes before the dome's own move, because the driver can move the
// shutter again when the dome parks (DOME_SHUTTER_PARK_POLICY). A shutter
// at the other end may still begin to move, so the shutter's own move
// judges that one (interruptedmoves.go).
func (o *operator) judgeShutter(ctx context.Context, c procCall, h handle) error {
	property := shutterTargets[string(observatory.StateParked)].property
	was, interrupted := o.stops.interruptedMove(c.res.record(), property)
	// A roll-off roof has no shutter.
	if _, ok := h.client().Property(h.name, property); !interrupted || !ok {
		o.judgeInterrupted(c, property)
		return nil
	}
	var p indi.Property
	err := h.client().WaitFor(ctx, func(s *indi.Store) bool {
		now, ok := s.Property(h.name, property)
		p = now
		return !ok || now.State != indi.Busy
	})
	if err != nil {
		return err
	}
	if p.State != indi.Alert && slices.Equal(p.On(), was.to) {
		o.judgeInterrupted(c, property)
		return nil
	}
	if p.State == indi.Alert || len(p.On()) == 0 {
		o.judgeInterrupted(c, property)
		c.move.property = property
		return stoppedShort{h.String() + " may have moved its shutter before the operator restarted, and the shutter did not arrive"}
	}
	return nil
}

// shutterTargets maps a dome's park state to the shutter switch:
// Parked closes the shutter, and Unparked opens it.
var shutterTargets = map[string]switchTarget{
	"Parked":   {"DOME_SHUTTER", "SHUTTER_CLOSE", "closing the shutter of", "closed its shutter", "closed"},
	"Unparked": {"DOME_SHUTTER", "SHUTTER_OPEN", "opening the shutter of", "opened its shutter", "open"},
}

// move brings one switch property of a device to its target, and returns
// the device's handle, which is a new one when the connection was lost on
// the way. Each pass of the loop reads the property and does one thing,
// so a change that arrives during a wait is never missed.
func (o *operator) move(c procCall, h handle, target switchTarget, report func(string)) (handle, error) {
	m := c.move
	m.property = target.property
	key := c.res.record()
	// before is where a move that this action did not start was going, and
	// mayStart is true while an interrupted one can still begin.
	was, mayStart := o.stops.interruptedMove(key, target.property)
	before := was.to
	// An earlier run can have given up waiting for the answer to its
	// change. The driver can still get that change, and a second one could
	// stop the move that the first one starts. other is such a change to
	// another position, as when an unpark had no answer and it rains.
	other := o.stops.takeUnanswered(key, target.property)
	if other != nil {
		other.answerBy = time.Now().Add(interruptedWait)
	}
	if other != nil && other.to == target.member && !m.sent {
		m.change, m.sent, other = other, true, nil
	}
	defer func() {
		if unanswered, _ := m.unanswered(); unanswered {
			o.stops.leaveUnanswered(key, target.property, m.change)
		} else if other != nil {
			o.stops.leaveUnanswered(key, target.property, other)
		}
	}()
	if m.sent {
		landed := m.flying()
		defer func() { landed() }()
	}
	looked := false
	for {
		now := m.turn
		if m.sent {
			now = m.watch
		}
		if now.Err() != nil {
			return h, o.endOfWait(now, m, h, target)
		}
		if other != nil {
			unanswered, waiting := other.client.Unanswered(other.sent)
			if waiting {
				report("waiting for " + h.String() + " to answer an earlier change")
				if !other.answered(now) {
					return h, fmt.Errorf("%s did not answer an earlier change after %s, so the operator sent no other one", h, duration(interruptedWait))
				}
				continue
			}
			// Without an answer, that move began only if the device is not
			// where it was.
			before = []string{other.to}
			if unanswered {
				before = other.was
			}
			other = nil
		}
		p, ok := h.property(now, target.property)
		on := ok && p.State != indi.Alert && isOn(p, target.member)
		if ok && slices.Equal(p.On(), was.to) {
			mayStart = false
		}
		switch {
		case !ok && !m.sent:
			return h, fmt.Errorf("no %s on %s", target.property, h)
		case !ok && h.ready():
			return h, m.short(h.String() + " came back without " + target.property + " after the move started")
		case !ok:
			next, err := o.returned(now, c, m, h, report)
			if err != nil {
				if now.Err() != nil {
					err = o.endOfWait(now, m, h, target)
				}
				return h, err
			}
			h = next
			continue
		case p.State == indi.Busy:
			// Whoever started this move, a person can stop it.
			before = p.On()
			if isOn(p, target.member) {
				report(target.doing + " " + h.String())
			} else {
				report("waiting for " + h.String() + " to end the move to " + movingTo(h.d.kind, p))
			}
			_ = h.client().WaitFor(now, func(s *indi.Store) bool {
				p, ok := s.Property(h.name, target.property)
				return !ok || p.State != indi.Busy
			})
			m.changed = m.changed || isOn(p, target.member)
			continue
		case mayStart && p.State != indi.Alert && len(p.On()) > 0 && time.Now().Before(was.until):
			was.watch(now, h, p, report)
			continue
		case on:
			o.judgeInterrupted(c, target.property)
			m.sent = false
			return h, nil
		case (m.sent || before != nil) && !looked && p.State != indi.Alert && len(p.On()) == 0:
			// A driver that starts defines its park property with no
			// member On, and says where the device is right after that.
			looked = true
			wait, cancel := context.WithTimeout(now, propertyWait)
			_ = h.client().WaitFor(wait, func(s *indi.Store) bool {
				p, ok := s.Property(h.name, target.property)
				return !ok || p.State == indi.Alert || len(p.On()) > 0
			})
			cancel()
			continue
		case m.waitsForAnswer():
			if errors.Is(m.change.settle(now), errNoAnswer) {
				return h, noAnswer(h, target)
			}
			continue
		case m.neverBegan(p):
			m.sent, m.change, m.again = false, nil, true
			continue
		case m.sent || (before != nil && (p.State == indi.Alert || !slices.Equal(p.On(), before))):
			o.judgeInterrupted(c, target.property)
			m.sent = true
			why := " stopped before it was " + target.found
			if m.resumed && !m.changed {
				why = " is not " + target.found + ", and it may have started to move before the operator restarted"
			}
			return h, stoppedShort{h.String() + why}
		}
		if err := o.mayMove(h.d); err != nil {
			return h, err
		}
		if m.opens && o.holdsBack(o.snapshot(), c) != "" {
			// The rain can start while `moved` is stored.
			if m.stored {
				m.takeBack()
				m.stored = false
			}
			if err := o.awaitOpening(now, c, report); err != nil {
				return h, err
			}
			continue
		}
		if !m.stored || m.again {
			o.judgeInterrupted(c, target.property)
			if err := o.storeMoved(now, m, target.doing+" "+h.String()); err != nil {
				return h, fmt.Errorf("the API server did not store that %s starts to move: %w", h, err)
			}
			m.stored, m.again = true, false
			// The device can have moved during the write, so read again.
			continue
		}
		if interfaces[h.d.kind].locks {
			// Park locks can refuse this move, so send each driver the
			// current park states first (locks.go).
			o.relayLocks(o.snapshot())
		}
		report(target.doing + " " + h.String())
		sent, err := h.client().SetSwitches(h.name, target.property, map[string]bool{target.member: true})
		if errors.Is(err, indi.ErrNotConnected) || errors.Is(err, indi.ErrNotDefined) || errors.Is(err, indi.ErrInvalid) {
			// The client wrote nothing.
			return h, fmt.Errorf("%s: %w", h, err)
		}
		m.sent, m.change = true, &sentChange{client: h.client(), sent: sent, to: target.member, was: p.On(), answerBy: time.Now().Add(interruptedWait)}
		landed := m.flying()
		defer func() { landed() }()
		if err != nil {
			continue
		}
		err = m.change.settle(m.watch)
		if errors.Is(err, errNoAnswer) {
			return h, noAnswer(h, target)
		}
		var alert *indi.AlertError
		if errors.As(err, &alert) {
			if worked, known := h.client().Worked(sent); known && !worked {
				m.sent = false
				return h, fmt.Errorf("%s: %w", h, err)
			}
		}
		m.changed = true
	}
}

// storeMoved records `moved` before a change is sent. After
// closeStoreWait, a move that closes goes ahead without the record, and
// the status writer goes on trying to store it.
func (o *operator) storeMoved(ctx context.Context, m *moveLog, doing string) error {
	if !m.closes {
		return m.store(ctx, doing)
	}
	limited, cancel := context.WithTimeout(ctx, closeStoreWait)
	defer cancel()
	if err := m.store(limited, doing); ctx.Err() != nil {
		return err
	}
	return nil
}

// endOfWait returns the error of a wait that its context ended. A move
// that is not known to have ended counts as one that stopped short.
func (o *operator) endOfWait(ctx context.Context, m *moveLog, h handle, target switchTarget) error {
	cause := context.Cause(ctx)
	if m.sent && errors.Is(cause, context.DeadlineExceeded) {
		return m.short(h.String() + " did not report that it was " + target.found + " in time")
	}
	return cause
}

// movingTo names the state that a moving device is on its way to.
func movingTo(kind observatory.Kind, p indi.Property) string {
	for state, target := range interfaces[kind].states {
		if target.property == p.Name && isOn(p, target.member) {
			return state
		}
	}
	for state, target := range shutterTargets {
		if target.property == p.Name && isOn(p, target.member) {
			return "the shutter's " + state + " position"
		}
	}
	return "its last target"
}

// returned waits until a device whose connection was lost during a move
// is connected again.
func (o *operator) returned(ctx context.Context, c procCall, m *moveLog, h handle, report func(string)) (handle, error) {
	t := o.snapshot()
	ref, placed := o.actsThrough(t, c, h.d)
	if !placed {
		return h, m.short(h.String() + " lost its server during the move")
	}
	next, err := o.awaitSetUp(ctx, report, ref, h.d, handle{})
	if err == nil && next.server == nil {
		err = m.short(h.String() + " was disconnected during the move")
	}
	if err != nil {
		return h, err
	}
	return next, nil
}

// storedMove reports whether the API server has `moved` for action i of
// the run, and what the device does. An object that is gone keeps no record.
// An unpark of a mount also waits until lastPark no longer says Parked. If
// the operator and the mount's driver both ended right after the change, the
// dome would otherwise close over a mount that unparks (silentmounts.go).
func storedMove(t *tree, c procCall, run observatory.ProcedureRun, i int) bool {
	if d, ok := t.device(c.res.kind, c.res.name()); ok && d.kind == observatory.MountKind && d.object.Metadata.UID == c.res.meta.UID &&
		c.actions[i].opens() && d.object.Status.LastPark == observatory.StateParked {
		return false
	}
	return storedAction(t, c, run, i, func(a observatory.ActionRun) bool {
		// A CRD from before `sentMove` drops it. Otherwise the property has
		// to be stored before the change goes out: a later operator takes a
		// shutter that the record doesn't name for one that was never sent.
		want := run.Actions[i].SentMove
		return a.Moved && a.Summary == run.Actions[i].Summary &&
			(a.SentMove == nil || (a.SentMove.Property == want.Property && a.SentMove.Time.Equal(want.Time)))
	})
}

// storedAction reports whether the API server has action i of the run as
// Running, with a record that is accepts.
func storedAction(t *tree, c procCall, run observatory.ProcedureRun, i int, is func(observatory.ActionRun) bool) bool {
	d, ok := t.device(c.res.kind, c.res.name())
	if !ok || d.object.Metadata.UID != c.res.meta.UID {
		return true
	}
	return slices.ContainsFunc(d.object.Status.Procedures, func(s observatory.ProcedureRun) bool {
		return s.Trigger == run.Trigger && isRunFor(s, *run.Since, time.Time{}) && len(s.Actions) == len(run.Actions) &&
			is(s.Actions[i]) && s.Actions[i].State == observatory.StepRunning &&
			s.Actions[i].StartTime != nil && s.Actions[i].StartTime.Equal(*run.Actions[i].StartTime)
	})
}
