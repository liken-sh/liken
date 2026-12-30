package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

type room struct {
	theater
	player   player
	control  control
	receiver receiver
	tv       television
	display  display
	screen   screen
	input    input
	volume   *level
}

func (s cluster) resolve(t theater) room {
	spec := t.Spec
	ns := t.Namespace + "/"
	r := room{
		theater:  t,
		player:   s.players[ns+spec.Player.Name],
		control:  s.controls[ns+spec.Control.Name],
		receiver: s.receivers[spec.Receiver.Name],
		tv:       s.televisions[spec.Television.Name],
		display:  s.displays[spec.Display.Name],
	}
	r.screen = r.control.Status.Player.Screen
	for _, in := range r.receiver.Spec.Inputs {
		if in.Name == spec.Input {
			r.input = in
			break
		}
	}
	return r
}

func (r room) controls() bool { return r.Spec.Mode == "Control" && r.live() }

func (r room) binding() binding {
	return binding{r.player.ref(), r.control.ref(), r.receiver.ref(), r.tv.ref(), r.display.ref(), r.control.Status.Player.Session}
}

func (r room) conflict(s cluster) string {
	for key, other := range s.rooms {
		if key == r.key() {
			continue
		}
		b := other.Status.Binding
		same := r.Namespace == other.Namespace
		// A room moving away from a device still owns its old report until
		// the finalizer has drained it. Taking over earlier can erase the
		// new owner's source or provider during the old room's cleanup.
		claims := func(p, c, a, t, d string) bool {
			return same && (p == r.Spec.Player.Name || c == r.Spec.Control.Name) || a == r.Spec.Receiver.Name ||
				t != "" && t == r.Spec.Television.Name || d != "" && d == r.Spec.Display.Name
		}
		spec := other.Spec
		if other.live() && spec.Mode == "Control" && claims(spec.Player.Name, spec.Control.Name, spec.Receiver.Name, spec.Television.Name, spec.Display.Name) ||
			claims(b.Player.Name, b.Control.Name, b.Receiver.Name, b.Television.Name, b.Display.Name) {
			return key
		}
	}
	return ""
}

type check struct{ reason, message string }

func issue(reason, format string, args ...any) check {
	return check{reason, fmt.Sprintf(format, args...)}
}

func (r *room) validate(s cluster) check {
	if r.controls() {
		if other := r.conflict(s); other != "" {
			return issue("ConflictingClaim", "Theater %s also claims part of this room", other)
		}
	}
	for _, item := range []struct {
		kind, name string
		meta       Metadata
	}{
		{"Player", r.Spec.Player.Name, r.player.Metadata},
		{"PlayerControl", r.Spec.Control.Name, r.control.Metadata},
		{"Receiver", r.Spec.Receiver.Name, r.receiver.Metadata},
		{"Television", r.Spec.Television.Name, r.tv.Metadata},
		{"Display", r.Spec.Display.Name, r.display.Metadata},
	} {
		if item.name != "" && s.missing[strings.ToLower(item.kind)+"s"] {
			installer := installers[item.kind]
			return issue("MissingReference", "The cluster has no %s kind, so install %s: https://liken.sh/%s/docs/guides/install/", item.kind, installer, strings.TrimSuffix(installer, "-operator"))
		}
		if item.name != "" && !item.meta.live() {
			return issue("MissingReference", "%s %s is missing or terminating", item.kind, item.name)
		}
	}
	if r.control.Spec.Player.Name != r.player.Name {
		return issue("WiringMismatch", "PlayerControl %s names Player %q, want %q", r.control.Name, r.control.Spec.Player.Name, r.player.Name)
	}
	spec, ack, p := r.player.Spec.Control, r.player.Status.Control, r.control.Status.Player
	if spec.Mode != "External" || spec.Name != r.control.Name || ack.Mode != spec.Mode || ack.Name != spec.Name || p.UID != r.player.UID || p.Session == "" {
		return issue("WaitingForPlayer", "Player %s must acknowledge External with PlayerControl %s and report its session", r.player.Name, r.control.Name)
	}
	if ack.ObservedGeneration != r.player.Generation || p.Generation != r.player.Generation {
		return issue("WaitingForPlayer", "Waiting for Player %s and PlayerControl %s to report generation %d", r.player.Name, r.control.Name, r.player.Generation)
	}
	if r.screen.Node == "" || r.screen.Monitor == "" {
		return issue("WaitingForPlayer", "Player %s has no allocated screen", r.player.Name)
	}
	if r.screen.Node != r.input.Machine || r.screen.Monitor != r.input.Monitor {
		return issue("WiringMismatch", "Receiver %s input %q must connect to node %s and monitor %s", r.receiver.Name, r.Spec.Input, r.screen.Node, r.screen.Monitor)
	}
	if r.tv.Name != "" {
		if r.tv.Status.condition("InCharge").Status != conditions.True || r.display.Name != r.screen.Monitor || r.display.Status.Node != "" && r.display.Status.Node != r.screen.Node || !slices.Contains(r.tv.Status.Displays, ref{r.display.Name}) {
			return issue("WiringMismatch", "Television %s must be InCharge and list Display %s on node %s", r.tv.Name, r.screen.Monitor, r.screen.Node)
		}
	}
	if r.controls() {
		if !r.receiver.Status.direct(r.receiver.Generation) {
			return issue("WaitingForDevice", "Waiting for Receiver %s to report ControlReady=True with reason DirectControl at generation %d", r.receiver.Name, r.receiver.Generation)
		}
		if r.tv.Name != "" && !r.tv.Status.direct(r.tv.Generation) {
			return issue("WaitingForDevice", "Waiting for Television %s to report ControlReady=True with reason DirectControl at generation %d", r.tv.Name, r.tv.Generation)
		}
	}
	return r.scale()
}

// A power edit can arrive before either acknowledgement. Keep the
// previous edge and request IDs across that interval, or the off press
// published for the new generation looks like a startup snapshot.
func (r room) awaitingGeneration() bool {
	spec := r.player.Spec.Control
	p := r.control.Status.Player
	return r.controls() && r.Status.Binding == r.binding() && p.Session != "" && spec.Mode == "External" && spec.Name == r.control.Name &&
		(r.player.Status.Control.ObservedGeneration != r.player.Generation || p.Generation != r.player.Generation)
}
