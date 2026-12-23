package main

import (
	"context"
	"time"

	"github.com/liken-sh/liken/equipment-operator/equipment"
	"github.com/liken-sh/liken/kubernetes/informer"
)

type ReceiverVolumeCommand struct {
	ID    string   `json:"id"`
	At    string   `json:"at"`
	Level *float64 `json:"level,omitempty"`
	Mute  *bool    `json:"mute,omitempty"`
}

type volumeRequest struct {
	guard *ReceiverVolumeCommand
	ReceiverVolumeCommand
	spec        ReceiverSpec
	generation  int64
	disconnects uint64
	maximum     float64
	rejection   string
}

func volumeCommand(r *Receiver) *ReceiverVolumeCommand {
	if r.Status.Commands == nil {
		return nil
	}
	return r.Status.Commands.Volume
}

// deliverVolume queues a command from the Receiver watch at once. A pass
// can wait for a status write to finish and then for its own read. During
// a hold it would then see only some of the commands. A pass still takes
// the baseline, and any command whose spec the unit has yet to adopt.
// Until it does, nothing may go out under the old spec.
func (c *controller) deliverVolume(object any) {
	receiver, err := informer.Convert[Receiver](object)
	if err != nil {
		informer.Report("the Receivers", err)
		return
	}
	held, ok := c.volumeUnits.Load(receiver.Metadata.Name)
	if !ok {
		return
	}
	unit := held.(*receiverUnit)
	ready := func() bool {
		return c.receivers.reopened.Load() == c.recovered.Load() && unit.drives(&receiver)
	}
	if !unit.volumes.dropUnless(ready, &receiver) {
		unit.takeVolumeCommand(&receiver, false)
	}
}

// drives reports whether the unit controls the device that r declares
// and has adopted this generation of its spec.
func (u *receiverUnit) drives(r *Receiver) bool {
	return r.Metadata.UID == u.reference.UID &&
		r.Metadata.Generation == u.generation.Load() &&
		u.address == u.resolveAddress(&r.Spec)
}

func (u *receiverUnit) takeVolumeCommand(r *Receiver, baseline bool) {
	command := u.volumes.read(r, baseline)
	if command == nil {
		return
	}
	request := volumeRequest{
		ReceiverVolumeCommand: *command,
		spec:                  r.Spec,
		generation:            r.Metadata.Generation,
		disconnects:           u.disconnects.Load(),
	}
	if r.Spec.Volume != nil {
		request.maximum = r.Spec.Volume.Max
	}
	request.rejection = u.rejectVolume(request)
	u.volumes.put(request)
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
		scale := u.driver.Capabilities().Volume
		if level < scale.Min || level > scale.Max ||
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

// applyVolumeRequest sends one request. It makes no API call, because one
// that takes as long as the client's repeat interval would hold back
// every command of a hold.
func (u *receiverUnit) applyVolumeRequest(ctx context.Context, request volumeRequest, replaced int) {
	if !u.volumeRequestHolds(ctx, request) {
		return
	}
	// The request may have expired or lost its connection in the queue.
	// An already rejected command must not become valid either.
	reason := request.rejection
	if reason == "" {
		reason = u.rejectVolume(request)
	}
	result := "Rejected"
	if reason == "" {
		if request.Level != nil && request.Mute != nil {
			result, reason = u.sendVolumePair(ctx, request, replaced)
		} else {
			result, reason = u.sendVolumeCommand(ctx, request, replaced)
		}
	}
	u.volumeResults.put(volumeResult{request, ReceiverCommandResult{ID: request.ID, Result: result, Reason: reason}})
}

// volumeRequestHolds checks a request against what the watch and the
// pass have already delivered.
func (u *receiverUnit) volumeRequestHolds(ctx context.Context, request volumeRequest) bool {
	return ctx.Err() == nil &&
		request.generation == u.generation.Load() &&
		u.address == u.resolveAddress(&request.spec) &&
		u.volumes.holds(request.ReceiverVolumeCommand)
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
	result, reason := u.sendVolumeCommand(ctx, first, replaced)
	if result == "Failed" {
		return result, reason
	}
	if why := u.unconfirmedVolume(muted, target); why != "" {
		return "Failed", why
	}
	state := mainZone(u.driver.State())
	if state.Volume == target && state.Mute == muted {
		return result, reason
	}
	// A newer command makes the second change itself.
	if !u.volumeRequestHolds(ctx, request) || u.rejectVolume(request) != "" {
		return "Failed", "Interrupted"
	}

	second.guard = &request.ReceiverVolumeCommand
	return u.sendVolumeCommand(ctx, second, 0)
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
