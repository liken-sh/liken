package main

import (
	"reflect"
	"time"

	"github.com/liken-sh/liken/midi-operator/roland"
	"github.com/liken-sh/liken/midi-operator/sequencer"
)

const (
	replyTimeout    = 500 * time.Millisecond
	packetGap       = 20 * time.Millisecond
	loadPerformance = 2 * time.Second

	// Power loss has no announcement. Tx Edit Data can be off, and a
	// keyboard's program change may not be echoed. After a quiet minute
	// check just the mode and selection. A failed read needs Identity again.
	quietCable = time.Minute
)

// cableTime belongs to one destination. The JV-2080 can drop a request
// made while it is still answering the previous one.
type cableTime struct {
	reader *instrument
	after  time.Time
}

func (c *cableTime) pause(d time.Duration) {
	if until := time.Now().Add(d); until.After(c.after) {
		c.after = until
	}
}

type instrument struct {
	item    synthesizerObject
	in, out sequencer.Address
	cable   *cableTime
	cache   *roland.Cache

	// waiting is the deadline of the only outstanding request.
	waiting, idle      time.Time
	checking           bool
	reason, detail     string
	state              roland.State
	publish, firstEdit time.Time

	lastID  string
	command *selectionRequest
	result  *selectionAnswer
}

func newInstrument(s synthesizerObject, in, out sequencer.Address) *instrument {
	u := &instrument{item: s, in: in, out: out, cable: &cableTime{}}
	// As on a Receiver, the command in the initial list is a baseline.
	// Even an unanswered command could have reached the instrument.
	if cmd := s.Status.Commands.Select; cmd != nil {
		u.lastID = cmd.ID
	}
	u.restart()
	return u
}

func (u *instrument) blind() bool { return u.item.Spec.MidiOut == nil }

func (u *instrument) release() {
	if u.cable.reader == u {
		u.cable.reader = nil
		u.cable.pause(packetGap)
	}
	u.waiting = time.Time{}
}

func (u *instrument) restart() {
	u.release()
	u.cache = roland.New(u.item.Spec.Roland.DeviceID)
	u.reason, u.detail = "", ""
	u.checking = false
	u.idle = time.Time{}
	if u.blind() {
		u.observe(roland.State{}, reasonNoReturnPort, "No MIDI OUT is declared, so the instrument cannot answer")
	}
}

func (u *instrument) fail(reason, detail string) {
	u.release()
	if u.command != nil {
		u.finish("Failed", "NotConfirmed")
	}
	var state roland.State
	if reason == reasonDataRefused {
		state.DeviceID = u.cache.State().DeviceID
	}
	u.cache = roland.New(u.item.Spec.Roland.DeviceID)
	u.observe(state, reason, detail)
	u.idle = time.Now().Add(quietCable)
	u.takeCommand()
}

func (u *instrument) receive(msg sequencer.Message) {
	if u.blind() || u.reason == reasonConnectFailed {
		return
	}
	if msg.Data == nil {
		if !u.waiting.IsZero() {
			u.cable.pause(time.Until(u.waiting))
		}
		if u.command != nil {
			u.finish("Failed", "NotConfirmed")
		}
		u.restart()
		return
	}
	if msg.From != u.out {
		return
	}
	wasReady := u.cache.Ready()
	update := u.cache.Receive(msg.Data)
	if !update.Heard {
		return
	}
	u.idle = time.Now().Add(quietCable)
	if update.Unsupported {
		u.fail(reasonUnsupportedModel, "The instrument answered Identity but is not a Roland JV-2080")
		return
	}
	confirming := u.command != nil && u.command.confirming
	if update.Complete {
		u.release()
		u.checking = false
		u.confirm()
	}
	if update.PerformanceChanged && !confirming {
		u.cable.pause(loadPerformance)
	}
	if u.cache.Ready() {
		u.observe(u.cache.State(), reasonAnswered, "The Roland JV-2080 answered a data request")
		u.takeCommand()
	} else if wasReady && !update.Complete && u.waiting.IsZero() {
		u.cable.pause(packetGap)
	}
}

// Wait for the end of a level or pan sweep, but keep a long fade
// visible. An edit outside the status doesn't delay a pending write.
func (u *instrument) observe(state roland.State, reason, detail string) {
	if reason == u.reason && detail == u.detail && reflect.DeepEqual(state, u.state) {
		return
	}
	now := time.Now()
	if reason == reasonAnswered && u.reason == reason && onlyMixChanged(u.state, state) {
		if u.firstEdit.IsZero() {
			u.firstEdit = now
		}
		u.publish = earlier(now.Add(time.Second), u.firstEdit.Add(10*time.Second))
	} else {
		u.publish = now
	}
	u.reason, u.detail, u.state = reason, detail, state
}

func onlyMixChanged(a, b roland.State) bool {
	if len(a.Parts) != len(b.Parts) {
		return false
	}
	for i, p := range a.Parts {
		q := b.Parts[i]
		p.Level, p.Pan = q.Level, q.Pan
		if !reflect.DeepEqual(p, q) {
			return false
		}
	}
	a.Parts, b.Parts = nil, nil
	return reflect.DeepEqual(a, b)
}

func (u *instrument) deadline() time.Time {
	next := earlier(u.waiting, u.publish)
	if !u.waiting.IsZero() || u.cable.reader != nil || u.reason == reasonConnectFailed {
		return next
	}
	if u.command != nil || !u.blind() && (u.reason == "" || u.reason == reasonAnswered && !u.cache.Ready()) {
		if u.cable.after.IsZero() {
			return time.Now()
		}
		return earlier(next, u.cable.after)
	}
	if !u.blind() {
		idle := u.idle
		if idle.Before(u.cable.after) {
			idle = u.cable.after
		}
		return earlier(next, idle)
	}
	return next
}

func (u *instrument) step(b *instruments) {
	now := time.Now()
	if !u.waiting.IsZero() && !now.Before(u.waiting) {
		if u.cache.State().DeviceID == 0 || u.checking {
			u.fail(reasonNoAnswer, "The instrument did not answer. Check both cables, power and the device ID")
		} else {
			u.fail(reasonDataRefused, "The JV-2080 answered Identity but did not return the data. Check Rx Sys.Excl and GM mode")
		}
	}
	if !u.publish.IsZero() && !now.Before(u.publish) {
		u.write(b)
	}
	if !u.waiting.IsZero() || u.cable.reader != nil || time.Now().Before(u.cable.after) || u.reason == reasonConnectFailed {
		return
	}
	if u.command != nil {
		u.selectSound(b)
		return
	}
	if u.blind() {
		return
	}
	// A request takes the instrument time while it plays. So the checks of
	// a quiet instrument wait while a Sequencer plays it.
	if !u.idle.IsZero() && !now.Before(u.idle) && b.clocks.play(u.in) {
		u.idle = now.Add(quietCable)
	}
	if u.reason != "" && u.reason != reasonAnswered {
		if now.Before(u.idle) {
			return
		}
		u.restart()
	}
	if !u.cache.Ready() {
		u.request(b, u.cache.Next())
	} else if !now.Before(u.idle) {
		u.checking = true
		u.request(b, u.cache.Check(0))
	}
}

func (u *instrument) request(b *instruments, packet []byte) {
	if err := b.router.SendSysEx(u.in, packet); err != nil {
		b.report(err.Error())
		u.fail(reasonNoAnswer, "The MIDI router could not send the request: "+err.Error())
		return
	}
	u.cable.reader = u
	gaps := time.Duration(u.cache.ReplyPackets() - 1)
	u.waiting = time.Now().Add(replyTimeout + gaps*packetGap)
}
