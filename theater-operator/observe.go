package main

import (
	"fmt"
	"strings"
)

func (h *history) observe(r room) comparison {
	p := r.control.Status.Player
	before := h.previous
	if h.binding != r.binding() || h.generation != r.Generation {
		*h = history{binding: r.binding(), generation: r.Generation, previous: p.Activity}
		return comparison{"Route", "use " + r.receiver.Name + " input " + r.input.Name}
	}
	h.remember(p.Activity)
	switch {
	case p.Power == "Off" && next(p.PowerAsk, before.PowerAsk) && p.PowerAsk.Action == "off":
		return comparison{"off", "check power before standby"}
	case p.Power != "Off" && p.Active && !before.Active:
		return comparison{"Playback", "wake and select " + r.input.Name}
	case p.Power != "Off" && p.Awake && !before.Awake:
		return comparison{"Screen", "wake and select " + r.input.Name}
	case p.Power != "Off" && (p.Active || p.Awake) && next(p.InputAsk, before.InputAsk):
		return comparison{p.InputAsk.Action, r.inputDecision(p.InputAsk.Action)}
	case next(p.VolumeAsk, before.VolumeAsk):
		if r.volume == nil {
			return comparison{"Volume", "adjust sinks"}
		}
		if !r.volume.accepts(p.VolumeAsk.Level) {
			return comparison{"Volume", "leave equipment alone"}
		}
		return comparison{"Volume", fmt.Sprintf("set level %g and mute %t", p.VolumeAsk.Level, p.VolumeAsk.Mute)}
	case !p.Active && !p.Awake && (before.Active || before.Awake):
		return comparison{"Sleep", "leave equipment alone"}
	case r.Status.Observed.Input != r.receiver.Status.Zones.Main.Input:
		return comparison{"Input", "leave equipment alone"}
	}
	return h.proposal
}

func (r room) inputDecision(action string) string {
	var actions []string
	if r.needsInput() {
		actions = append(actions, "select "+r.input.Name)
	}
	if action == "show" && r.visible().Ready {
		actions = append(actions, "show "+r.display.Name)
	}
	if len(actions) == 0 {
		return "leave equipment alone"
	}
	return strings.Join(actions, " and ")
}
