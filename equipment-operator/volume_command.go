package main

import (
	"context"
	"time"

	"github.com/liken-sh/liken/equipment-operator/equipment"
)

// Clients patch commands independently of the operator's observations.
// The sender records its results separately so an observation cannot
// clear a command or overwrite a newer result.
type ReceiverCommands struct {
	Volume *ReceiverVolumeCommand `json:"volume,omitempty"`
}

type ReceiverVolumeCommand struct {
	ID    string   `json:"id"`
	At    string   `json:"at"`
	Level *float64 `json:"level,omitempty"`
	Mute  *bool    `json:"mute,omitempty"`
}

type ReceiverResults struct {
	Volume *VolumeResult `json:"volume,omitempty"`
}

type VolumeResult struct {
	ID     string `json:"id"`
	Result string `json:"result"`
	Reason string `json:"reason,omitempty"`
}

type volumeRequest struct {
	sessionAt string
	guard     *ReceiverVolumeCommand
	ReceiverVolumeCommand
	legacy      bool
	generation  int64
	disconnects uint64
	maximum     float64
	rejection   string
}

func (u *receiverUnit) takeVolumeCommand(r *Receiver, skip bool) {
	commands := r.Status.Commands
	if commands == nil || commands.Volume == nil || commands.Volume.ID == u.volumeID {
		return
	}
	u.volumeID = commands.Volume.ID
	if skip || u.volumeID == "" {
		return
	}
	request := volumeRequest{
		ReceiverVolumeCommand: *commands.Volume,
		sessionAt:             sessionVolumeAt(r),
		generation:            r.Metadata.Generation,
		disconnects:           u.disconnects.Load(),
	}
	if r.Spec.Volume != nil {
		request.maximum = r.Spec.Volume.Max
	}
	request.rejection = u.rejectVolume(request)
	u.volumeAsks.put(request)
}

func (u *receiverUnit) rejectVolume(request volumeRequest) string {
	at, err := time.Parse(time.RFC3339Nano, request.At)
	if err != nil || request.Level == nil && request.Mute == nil {
		return "InvalidCommand"
	}
	if age := time.Since(at); age < 0 || age >= 5*time.Second {
		return "Expired"
	}
	state := u.driver.State()
	if state.Reachable != equipment.ConditionTrue || !u.driver.FirstReadDone() ||
		request.disconnects != u.disconnects.Load() {
		return "Unreachable"
	}
	if !u.driver.MainVolumeRead(request.Level != nil, request.Mute != nil) {
		return "Unreachable"
	}
	if request.Level != nil {
		level := *request.Level
		resolution := u.driver.VolumeResolution()
		steps := stepsFromScale(level, resolution)
		if level < 0 || level > 100 || (u.denonClient != nil && level > 98) ||
			float64(steps) != level*float64(resolution) {
			return "InvalidLevel"
		}
		zone := mainZone(state)
		if request.maximum > 0 && level > request.maximum ||
			zone.VolumeMaxStable && zone.VolumeMax != equipment.Unknown && steps > zone.VolumeMax {
			return "AboveMaximum"
		}
	}
	return ""
}

func (u *receiverUnit) applyVolumeRequest(ctx context.Context, request volumeRequest, replaced int) {
	if request.legacy {
		u.sendVolumeAsk(ctx, request, replaced)
		return
	}
	if request.generation != u.generation.Load() || !u.startVolumeCommand(ctx, request) {
		return
	}
	// A retry on the API server may outlast the press or the receiver
	// connection. An already rejected press must not become valid either.
	reason := request.rejection
	if reason == "" {
		reason = u.rejectVolume(request)
	}
	result := "Rejected"
	if reason == "" {
		if ctx.Err() != nil || request.generation != u.generation.Load() || u.volumeAsks.pending() {
			return
		}
		if request.Level != nil && request.Mute != nil {
			result, reason = u.sendVolumePair(ctx, request, replaced)
		} else {
			result, reason = u.sendVolumeAsk(ctx, request, replaced)
		}
	}
	u.finishVolumeCommand(ctx, request.ReceiverVolumeCommand, result, reason)
}

// The amplifier may never apply a queued command. Confirm the mute
// before raising the level, or the level before unmuting, so a partial
// change cannot expose the louder setting.
func (u *receiverUnit) sendVolumePair(ctx context.Context, request volumeRequest, replaced int) (string, string) {
	first, second := request, request
	muted := *request.Mute
	target := stepsFromScale(*request.Level, u.driver.VolumeResolution())
	if muted {
		first.Level, second.Mute = nil, nil
	} else {
		first.Mute, second.Level = nil, nil
	}
	result, reason := u.sendVolumeAsk(ctx, first, replaced)
	if result == "Failed" {
		return result, reason
	}
	if why := u.unconfirmedVolume(muted, target); why != "" {
		return "Failed", why
	}
	if !u.stillCurrent(ctx, request) {
		return "Failed", "Interrupted"
	}
	// A knob change during the API read must also stop the second send.
	if why := u.unconfirmedVolume(muted, target); why != "" {
		return "Failed", why
	}
	state := mainZone(u.driver.State())
	if state.Volume == target && state.Mute == muted {
		return result, reason
	}

	second.guard = &request.ReceiverVolumeCommand
	return u.sendVolumeAsk(ctx, second, 0)
}

func (u *receiverUnit) unconfirmedVolume(muted bool, target int) string {
	state := mainZone(u.driver.State())
	if muted && !state.Mute {
		return "MuteUnconfirmed"
	}
	if !muted && state.Volume != target {
		return "LevelUnconfirmed"
	}
	return ""
}

func (u *receiverUnit) stillCurrent(ctx context.Context, request volumeRequest) bool {
	read, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	receiver, err := GetReceiver(u.client.withContext(read), u.name)
	if err != nil || !u.currentVolumeRequest(receiver, request) ||
		receiver.Status.Results == nil || receiver.Status.Results.Volume == nil {
		return false
	}
	result := receiver.Status.Results.Volume
	return result.ID == request.ID && result.Result == "Started" && read.Err() == nil &&
		!u.volumeAsks.pending() && u.rejectVolume(request) == ""
}

func (u *receiverUnit) setVolumeStep(ask volumeRequest, target int) error {
	if ask.guard != nil && u.denonClient != nil {
		halves := stepsFromScale(*ask.guard.Level, u.driver.VolumeResolution())
		return u.denonClient.CompleteVolumeChange(halves, *ask.guard.Mute)
	}
	if target != equipment.Unknown {
		return u.driver.SetVolume(equipment.MainZone, target)
	}
	return u.driver.SetMute(equipment.MainZone, *ask.Mute)
}
