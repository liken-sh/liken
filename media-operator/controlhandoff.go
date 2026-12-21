package main

func (p *Player) controlChoice() ControlChoice {
	if p.Spec.Control == nil {
		return ControlChoice{Mode: controlLocal}
	}
	return *p.Spec.Control
}

func (o *operator) reconcileControl(pass controlPass, key string, p *Player, plays []Play, desired *PlayerStatus) {
	choice := p.controlChoice()
	ready := !pass.failed && !pass.blocked[key]
	var b *controlBinding
	if choice.Mode == controlExternal {
		control := pass.matched[key]
		ready = ready && control != nil
		if ready {
			report := o.playerReport(p, plays, desired, control.Status.Player)
			b, ready = o.bindControl(key, p, control, report)
		}
	}
	o.observeControl(p, key, desired, b, plays)
	if ready {
		desired.Control = &ControlStatus{Mode: choice.Mode, Name: choice.Name, ObservedGeneration: p.Metadata.Generation}
	} else if old := p.Status.Control; old != nil && old.ObservedGeneration != p.Metadata.Generation && (old.Mode == controlLocal || old.Mode == controlExternal) {
		desired.Control = old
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
	var term providerTerm
	session := controlLocal + "/" + p.Metadata.UID
	if p.controlChoice().Mode == controlExternal {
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
	devices := o.sinkDevices(p.Spec.Sinks, desired.Sinks)
	for i := range devices {
		devices[i].session = session
		devices[i].term = term
	}
	o.levels.observe(key, devices, o.caughtUp())
}
