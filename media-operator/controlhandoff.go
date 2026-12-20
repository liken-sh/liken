package main

// A stale receiver can still hold a session after the operator restarts,
// even when this player has no screen allocation. Release the session
// before acknowledging the new generation. The session writer drains
// in-flight remote requests under its lock.
func (o *operator) releaseLegacy(key string) bool {
	lookup := o.receiverLookup()
	lookup.list()
	if lookup.failed {
		return false
	}
	previous := o.receiverSessions[key]
	for i := range lookup.items {
		r := &lookup.items[i]
		name := r.Metadata.Name
		if previous.receiver == name && previous.uid != r.Metadata.UID {
			o.sessions.forget(name, key)
			previous.receiver = ""
		}
		if r.Spec.Session != nil && r.Spec.Session.Player == key {
			delete(o.specReleased, name)
		}
		if s := currentSession(r); s != nil && s.Player != key {
			// The room may already serve another player. Only the old
			// spec session and this player's cached requests can remain.
			if r.Spec.Session != nil && r.Spec.Session.Player == key {
				if err := ReleaseReceiverSpecSession(o.client, name, r.Metadata.UID); err != nil {
					return false
				}
				o.specReleased[name] = true
			}
			if previous.receiver == name {
				o.sessions.forget(name, key)
				previous.receiver = ""
			}
			continue
		}
		if currentSession(r) != nil {
			if !o.removeSession(name, r.Metadata.UID) {
				return false
			}
			if previous.receiver == name {
				previous.receiver = ""
			}
		}
	}
	if previous.receiver != "" && !o.removeSession(previous.receiver, previous.uid) {
		return false
	}
	delete(o.receiverSessions, key)
	return true
}

func (o *operator) reconcileControl(pass controlPass, key string, p *Player, plays []Play, desired *PlayerStatus) {
	next := ControlStatus{Mode: controlLegacy, ObservedGeneration: p.Metadata.Generation}
	ready := !pass.failed && !pass.blocked[key]
	if choice := p.Spec.Control; choice != nil {
		next.Mode, next.Name = choice.Mode, choice.Name
		ready = ready && o.releaseLegacy(key)
	} else {
		ready = ready && !o.receiverLookup().failed && !o.receiverFaults[key]
		if desired.Receiver != nil {
			ready = ready && o.receiverSessions[key].receiver == desired.Receiver.Name
		} else if p.Status.Control != nil && p.Status.Control.Mode != controlLegacy && p.Spec.Display != nil {
			// A rollback during replacement of the idle pod has no screen to
			// match yet. Wait until this player's wiring can be checked.
			_, resolved := o.matchedScreen(p)
			ready = ready && resolved
		}
	}
	var b *controlBinding
	if next.Mode == controlExternal {
		control := pass.matched[key]
		ready = ready && control != nil
		if ready {
			report := o.playerReport(p, plays, desired, control.Status.Player)
			b, ready = o.bindControl(key, p, control, report)
		}
	}
	o.observeControl(p, key, desired, b, plays)
	if ready {
		desired.Control = &next
	} else if p.Status.Control != nil && p.Status.Control.ObservedGeneration != p.Metadata.Generation {
		desired.Control = p.Status.Control
	}
}

func (b *controlBinding) device() volumeDevice {
	if b == nil || b.provider == nil || b.provider.Volume == nil {
		return volumeDevice{}
	}
	v := b.provider.Volume
	if !v.Reachable || v.Max <= v.Min || v.Step <= 0 {
		return volumeDevice{}
	}
	d := volumeDevice{kind: deviceProvider, name: b.name, session: b.report.Session, term: b.term, reported: true,
		level: v.Level, mute: v.Mute, min: v.Min, max: v.Max, step: v.Step}
	if v.Indicator == "External" {
		d.indicator = relayIndicatorReceiver
	}
	return d
}

func (o *operator) observeControl(p *Player, key string, desired *PlayerStatus, b *controlBinding, plays []Play) {
	var devices []volumeDevice
	var term providerTerm
	var session string
	if p.Spec.Control != nil {
		session = p.Spec.Control.Mode + "/" + p.Metadata.UID
		if p.Spec.Control.Mode == controlExternal {
			switch {
			case !b.live(o.now()):
				o.levels.unavailable(key, o.caughtUp())
				return
			case b.provider.Volume != nil && b.provider.Volume.Reachable:
				if device := b.device(); device.reported {
					o.levels.observe(key, []volumeDevice{device}, o.caughtUp())
				} else {
					o.levels.unavailable(key, o.caughtUp())
				}
				return
			default:
				session, term = b.report.Session, b.term
			}
		}
		if o.passingThrough(p, plays) {
			o.levels.unavailable(key, o.caughtUp())
			return
		}
	}
	devices = o.volumeDevices(p, desired.Sinks)
	for i := range devices {
		devices[i].session = session
		devices[i].term = term
	}
	o.levels.observe(key, devices, o.caughtUp())
}
