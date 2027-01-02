package main

import (
	"encoding/json"
	"slices"
)

// The playback pod binds the same key names to home
// (sidecar/src/command/keys.rs).
var homeKeys = []string{"KEY_HOMEPAGE", "KEY_WWW"}

const (
	inputEnsure = "ensure"
	inputShow   = "show"
)

// Resolve focus once so a change of focus between input and volume
// cannot send the two effects of one press to different players.
func (o *operator) remotePress(namespace, controller string, payload []byte) {
	var event keyEvent
	if json.Unmarshal(payload, &event) != nil || (event.Value != 1 && event.Value != 2) {
		return
	}
	player, unit := o.focusedPlayer(namespace, controller)
	if unit == "" {
		return
	}
	if event.Value == 1 {
		if o.pressPower(namespace, controller, player, event.Key) {
			o.levels.consumePress(unit)
			return
		}
		if powerKey(event.Key) {
			return
		}
		o.ensureInput(unit, event.Key)
	}
	o.pressVolume(namespace, controller, player, unit, event)
}

// focusedPlayer returns the name and the namespace/name key of the
// Player that the controller has focus on, or two empty strings when it
// has focus on none. Every request that a controller press writes goes
// through it, so a controller with focus on another Player changes
// nothing on this one.
func (o *operator) focusedPlayer(namespace, controller string) (string, string) {
	player := o.focus.markFor(controllerKey(namespace, controller))
	if player == "" {
		return "", ""
	}
	return player, playerKey(namespace, player)
}

// Home asks to show the player even if the provider reports the
// input selected. The TV may be showing its own apps.
func (o *operator) ensureInput(focused, key string) {
	action := inputEnsure
	if slices.Contains(homeKeys, key) {
		action = inputShow
	}
	o.controlInput(focused, action)
}

// showForHomeAsk writes a show for a home action on a Player's commands
// topic, the same as a home press on a Remote, so a program that asks
// for home brings the Player back on screen. It skips a home action
// that has Remote set, because the playback pod published it for that
// Remote's press, and ensureInput already wrote the show for that press.
func (o *operator) showForHomeAsk(namespace, name string, payload []byte) {
	var ask mediaCommand
	if err := json.Unmarshal(payload, &ask); err != nil {
		return
	}
	if ask.Action != actionHome || ask.Remote != "" {
		return
	}
	o.controlInput(playerKey(namespace, name), inputShow)
}
