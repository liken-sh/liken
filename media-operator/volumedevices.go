package main

// This file connects the volume engine to the rest of the operator.
// Each pass tells the engine which devices control a Player's volume and
// the levels they report. The bus reader passes it each volume key press
// and each message on a Player's volume/commands topic.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/liken-sh/liken/kubernetes/apiclient"
)

func (o *operator) sinkDevices(selected []PlayerSink, sinks []PlayerSinkStatus) []volumeDevice {
	// status.sinks omits requests that the audio driver did not
	// allocate, so a sink's position need not match its spec entry.
	steps := make(map[string]int, len(selected))
	for index, sink := range selected {
		steps[audioRequestName(index)] = sink.VolumeStep
	}
	var devices []volumeDevice
	for _, each := range sinks {
		sink, err := o.view.Sink(each.Name)
		if err != nil {
			if !errors.Is(err, apiclient.ErrNotFound) {
				fmt.Fprintf(os.Stderr, "reading Sink %s: %v\n", each.Name, err)
			}
			continue
		}
		devices = append(devices, sinkDevice(sink, steps[each.Request]))
	}
	return devices
}

func sinkDevice(sink *Sink, step int) volumeDevice {
	if step == 0 {
		step = 5
	}
	device := volumeDevice{kind: deviceSink, name: sink.Metadata.Name, max: sink.maximum(), step: float64(step)}
	device.matchedAt = sink.matchedVolumeAt()
	if observed := sink.Status.Observed; observed.Volume != nil {
		device.level, device.reported = float64(*observed.Volume), true
		if observed.Mute != nil {
			device.mute = *observed.Mute
		}
	}
	return device
}

func (o *operator) writeVolumeAsk(unit string, device volumeDevice, ask VolumeAsk) error {
	switch device.kind {
	case deviceProvider:
		o.controlVolume(unit, device, ask)
		return nil
	case deviceSink:
		return patchSinkVolume(o.client, device.name, ask)
	}
	return fmt.Errorf("volume device %s has kind %q, want %q or %q", device.name, device.kind, deviceProvider, deviceSink)
}

// publishLevel publishes a Player's level on its volume topic, retained,
// so a screen that starts later receives the current level.
func (o *operator) publishLevel(unit string, payload []byte) {
	namespace, name, _ := strings.Cut(unit, "/")
	o.bus.Publish(playerVolumeTopic(o.topicBase, namespace, name), payload, true)
}

// volumeKeys maps controller key names to volume changes. A held step
// key moves one step on each repeat. A held mute key acts once, on the
// press, because pressVolume ignores its repeats.
var volumeKeys = map[string]volumeChange{
	"KEY_VOLUMEUP":   {step: 1},
	"KEY_VOLUMEDOWN": {step: -1},
	"KEY_MUTE":       {mute: muteToggle},
	"KEY_UNMUTE":     {mute: muteOff},
}

// pressVolume accepts repeats of a step key but never repeats mute.
func (o *operator) pressVolume(namespace, controller, player, unit string, event keyEvent) {
	change, bound := volumeKeys[event.Key]
	if !bound || (event.Value == 2 && change.step == 0) {
		return
	}
	trigger := fmt.Sprintf("remote %s: %s pressed with focus on player %s", controllerKey(namespace, controller), event.Key, player)
	o.levels.press(unit, change, trigger, event.Value == 2)
}

// volumeCommand is the JSON message on a Player's volume/commands topic.
// Step is "up" or "down". Mute is "toggle", true, or false. When both
// are set, the step wins.
type volumeCommand struct {
	Step string          `json:"step,omitempty"`
	Mute json.RawMessage `json:"mute,omitempty"`
}

// parseVolumeCommand returns false for a message that is not valid
// JSON or that has no step or mute that it recognizes.
func parseVolumeCommand(payload []byte) (volumeChange, bool) {
	var command volumeCommand
	if err := json.Unmarshal(payload, &command); err != nil {
		return volumeChange{}, false
	}
	switch command.Step {
	case "up":
		return volumeChange{step: 1}, true
	case "down":
		return volumeChange{step: -1}, true
	}
	switch string(command.Mute) {
	case `"toggle"`:
		return volumeChange{mute: muteToggle}, true
	case "true":
		return volumeChange{mute: muteOn}, true
	case "false":
		return volumeChange{mute: muteOff}, true
	}
	return volumeChange{}, false
}

// commandVolume passes a message from a Player's volume/commands topic
// to the engine as a press.
func (o *operator) commandVolume(namespace, name string, payload []byte) {
	unit := playerKey(namespace, name)
	topic := playerVolumeCommandsTopic(o.topicBase, namespace, name)
	change, ok := parseVolumeCommand(payload)
	if !ok {
		logLine(o.log, "player %s: %s on %s ignored, because it has no step and no mute", unit, payload, topic)
		return
	}
	o.levels.press(unit, change, fmt.Sprintf("player %s: %s on %s", unit, payload, topic), false)
}

func (o *operator) newVolumeEngine() *volumeEngine {
	return newVolumeEngine(o.writeVolumeAsk, o.publishLevel, o.log)
}
