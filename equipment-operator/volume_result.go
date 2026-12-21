package main

import (
	"context"
	"reflect"
)

// Only a writer that receives confirmation of its own Started patch may
// send to the receiver. Finding Started on a reread could mean another
// leader already sent the command.
func (u *receiverUnit) startVolumeCommand(ctx context.Context, request volumeRequest) bool {
	return u.recordCommandResult(ctx, "volume", ReceiverCommandResult{ID: request.ID, Result: "Started"}, func(r *Receiver) bool {
		return u.currentVolumeRequest(r, request)
	})
}

func (u *receiverUnit) finishVolumeCommand(ctx context.Context, command ReceiverVolumeCommand, result, reason string) {
	u.recordCommandResult(ctx, "volume", ReceiverCommandResult{ID: command.ID, Result: result, Reason: reason}, func(r *Receiver) bool {
		return u.currentVolumeCommand(r, command)
	})
}

// Recheck the generation in case the volume ceiling changed.
func (u *receiverUnit) currentVolumeRequest(r *Receiver, request volumeRequest) bool {
	return request.generation == r.Metadata.Generation &&
		u.currentVolumeCommand(r, request.ReceiverVolumeCommand)
}

func (u *receiverUnit) currentVolumeCommand(r *Receiver, command ReceiverVolumeCommand) bool {
	return r.Metadata.UID != "" && r.Metadata.UID == u.reference.UID &&
		r.Metadata.Generation == u.generation.Load() &&
		u.address == u.resolveAddress(&r.Spec) &&
		r.Status.Commands != nil && reflect.DeepEqual(r.Status.Commands.Volume, &command)
}
