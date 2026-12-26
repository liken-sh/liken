package behringer

import "time"

// restTime is how long a fader or a gain has to stay where it is before
// the driver reports it. The mixer sends a packet for each step of a
// control that somebody moves, many in a second, and each new value in
// the state is a write to the API server.
const restTime = time.Second

// moving has the controls that somebody moved less than restTime ago.
// Each one rests on its own, so a control that never stops doesn't hold
// back another.
type moving struct {
	controls map[query]movement
	// timer fires when the first of the controls has rested.
	timer *time.Timer
}

type movement struct {
	value value
	rests time.Time
}

func newMoving() *moving {
	timer := time.NewTimer(restTime)
	timer.Stop()
	return &moving{controls: map[query]movement{}, timer: timer}
}

// set records the newest value of a control and starts its rest again.
func (m *moving) set(q query, v value) {
	m.controls[q] = movement{value: v, rests: time.Now().Add(restTime)}
	m.schedule()
}

func (m *moving) forget(q query) {
	delete(m.controls, q)
	m.schedule()
}

func (m *moving) clear() {
	clear(m.controls)
	m.timer.Stop()
}

// rested returns the value of each control that has rested, and forgets
// those controls.
func (m *moving) rested() map[query]value {
	rested := map[query]value{}
	for q, control := range m.controls {
		if !time.Now().Before(control.rests) {
			rested[q] = control.value
			delete(m.controls, q)
		}
	}
	m.schedule()
	return rested
}

func (m *moving) schedule() {
	m.timer.Stop()
	var first time.Time
	for _, control := range m.controls {
		if first.IsZero() || control.rests.Before(first) {
			first = control.rests
		}
	}
	if !first.IsZero() {
		m.timer.Reset(time.Until(first))
	}
}
