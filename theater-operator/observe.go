package main

import (
	"fmt"
	"slices"
	"strings"
)

// The idle client sends its desired panel state on MQTT. Only media
// subscribes, so a legacy session is our evidence of a screen wake.
// Playback can be checked independently from unfinished Plays.
func (r room) activity(s cluster) Activity {
	if r.player.Spec.Control.Mode == "External" {
		return r.control.Status.Player.Activity
	}
	var a Activity
	if session := r.receiver.Status.Session; session != nil && session.Player == r.player.key() {
		a = session.Activity
	} else {
		a.Awake = r.player.Status.Panel == "On"
	}
	if r.player.Spec.Power == "Off" {
		a.Awake = false
	}
	a.Active = false
	for _, play := range s.plays {
		if play.Namespace == r.Namespace && slices.Contains(play.Spec.Players, r.player.Name) && play.Status.Phase != "Finished" {
			a.Active = true
			break
		}
	}
	return a
}

func (r room) tvEvidence(trigger string) string {
	session := r.tv.Status.Session
	if session == nil {
		return ""
	}
	switch trigger {
	case "Playback", "Screen":
		return session.WokeAt
	case "show":
		return session.ShowAt
	case "off":
		return session.PowerReadAt + session.StandbyAt
	}
	return ""
}

func (h *history) observe(s cluster, r room) comparison {
	a := r.activity(s)
	before := h.previous
	prior := r.Status.Comparison
	trigger := ""
	switch {
	case h.binding != r.binding() || h.generation != r.Generation:
		trigger = "Route"
	case a.PowerAsk.At != "" && a.PowerAsk.At != before.PowerAsk.At:
		trigger = a.PowerAsk.Action
	case a.Active && !before.Active:
		trigger = "Playback"
	case a.Awake && !before.Awake:
		trigger = "Screen"
	case a.InputAsk.At != "" && a.InputAsk.At != before.InputAsk.At:
		trigger = a.InputAsk.Action
	case a.VolumeAsk.At != "" && a.VolumeAsk.At != before.VolumeAsk.At:
		trigger = "Volume"
	case !a.Active && !a.Awake && (before.Active || before.Awake):
		trigger = "Sleep"
	case r.Status.Observed.Input != r.receiver.Status.Zones.Main.Input:
		trigger = "Input"
	}
	h.binding, h.generation, h.previous = r.binding(), r.Generation, a
	if trigger != "" {
		prior.Trigger = trigger
		prior.Proposed = r.decision(trigger, r.input.Name, a)
		h.evidence = h.lastTV[trigger]
	}
	h.lastTV = map[string]string{}
	for _, name := range []string{"Playback", "Screen", "show", "off"} {
		h.lastTV[name] = r.tvEvidence(name)
	}
	if r.player.Spec.Control.Mode == "External" {
		return comparison{Trigger: prior.Trigger, Proposed: prior.Proposed}
	}
	prior.Legacy, prior.Verdict = r.compare(prior, a, h.evidence)
	if prior.Verdict == "Mismatch" {
		prior.LastMismatch = fmt.Sprintf("%s. Legacy would %s. Theater would %s", prior.Trigger, prior.Legacy, prior.Proposed)
	}
	return prior
}

func (r room) decision(trigger, input string, a Activity) string {
	switch trigger {
	case "Playback", "Screen":
		return "wake and select " + input
	case "off":
		return "check power before standby"
	case "show", "ensure":
		actions := []string{}
		if r.needsInput() {
			actions = append(actions, "select "+input)
		}
		if trigger == "show" && r.tv.Name != "" && (r.player.Spec.Control.Mode != "External" || r.visible().Ready) {
			actions = append(actions, "show "+r.display.Name)
		}
		if len(actions) > 0 {
			return strings.Join(actions, " and ")
		}
	case "Volume":
		if r.volume == nil {
			return "adjust sinks"
		}
		return fmt.Sprintf("set level %g and mute %t", a.VolumeAsk.Level, a.VolumeAsk.Mute)
	case "Route":
		return "use " + r.receiver.Name + " input " + input
	}
	return "leave equipment alone"
}

func (r room) compare(c comparison, a Activity, prior string) (string, string) {
	s, t := r.receiver.Status.Session, r.tv.Status.Session
	if s == nil {
		return "no receiver session", "Unknown"
	}
	if s.Player != r.player.key() || s.Input != r.input.Name {
		return "use " + r.receiver.Name + " input " + s.Input + " for " + s.Player, "Mismatch"
	}
	p := r.player.Status.Receiver
	if p.Name == "" || p.Input == "" {
		return "waiting for the player route", "Unknown"
	}
	if p.Name != r.receiver.Name || p.Input != r.input.Name {
		return "use " + p.Name + " input " + p.Input, "Mismatch"
	}
	if r.tv.Name != "" {
		if t == nil {
			return "no television session", "Unknown"
		}
		if t.Player != s.Player || t.Display != r.display.Name {
			return "show " + t.Display + " for " + t.Player, "Mismatch"
		}
		switch c.Trigger {
		case "Playback", "Screen", "show", "off":
			if r.tvEvidence(c.Trigger) == prior || r.tvEvidence(c.Trigger) == "" {
				return "waiting for the television session", "Unknown"
			}
		}
	}
	if s.Active != a.Active || s.Awake != a.Awake {
		return "waiting for session flags", "Unknown"
	}
	switch c.Trigger {
	case "Volume":
		if r.volume == nil {
			return "adjust receiver", "Mismatch"
		}
		if !r.volume.Reachable {
			return "waiting for the receiver level", "Unknown"
		}
		if s.VolumeAsk.Level > r.volume.Max || s.VolumeAsk.Level < r.volume.Min {
			return "adjust receiver outside the theater limits", "Mismatch"
		}
	case "ensure", "show":
		z := r.receiver.Status.Zones.Main
		if !r.receiver.Status.reachable() || z.Input == "" || z.Power == "" {
			return "waiting for receiver power and input", "Unknown"
		}
	}
	legacy := r.decision(c.Trigger, s.Input, s.Activity)
	if legacy != c.Proposed {
		return legacy, "Mismatch"
	}
	return legacy, "Match"
}
