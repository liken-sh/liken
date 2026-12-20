package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/memo"
)

// Only a writer that receives confirmation of its own Started patch may
// send to the receiver. Finding Started on a reread could mean another
// leader already sent the command.
func (u *receiverUnit) startVolumeCommand(ctx context.Context, request volumeRequest) bool {
	return u.recordVolumeResult(ctx, VolumeResult{ID: request.ID, Result: "Started"}, func(r *Receiver) bool {
		return u.currentVolumeRequest(r, request)
	})
}

func (u *receiverUnit) finishVolumeCommand(ctx context.Context, command ReceiverVolumeCommand, result, reason string) {
	u.recordVolumeResult(ctx, VolumeResult{ID: command.ID, Result: result, Reason: reason}, func(r *Receiver) bool {
		return u.currentVolumeCommand(r, command)
	})
}

// Retry only the status write. A long outage must leave the queue free
// to handle a newer press, including one from a Player session.
func (u *receiverUnit) recordVolumeResult(ctx context.Context, result VolumeResult, current func(*Receiver) bool) bool {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	delay := 10 * time.Millisecond
	for ctx.Err() == nil {
		written, err := u.tryVolumeResult(ctx, result, current)
		if err == nil {
			return written && ctx.Err() == nil
		}
		u.log.printf("recording volume result %s for %s: %v", result.Result, result.ID, err)
		if errors.Is(err, apiclient.ErrNotFound) || errors.Is(err, apiclient.ErrForbidden) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(delay):
			delay = min(delay*2, 250*time.Millisecond)
		}
	}
	return false
}

func sessionVolumeAt(r *Receiver) string {
	if session := r.session(); session != nil && session.VolumeAsk != nil {
		return session.VolumeAsk.At
	}
	return ""
}

// A new session press can win a write conflict before the watch delivers
// it to the queue. Check the snapshot that supplied the command and its
// volume limits on every retry. Once sent, the result still belongs to
// that command even if a session press follows it.
func (u *receiverUnit) currentVolumeRequest(r *Receiver, request volumeRequest) bool {
	return request.generation == r.Metadata.Generation && request.sessionAt == sessionVolumeAt(r) &&
		u.currentVolumeCommand(r, request.ReceiverVolumeCommand)
}

func (u *receiverUnit) currentVolumeCommand(r *Receiver, command ReceiverVolumeCommand) bool {
	return r.Metadata.UID != "" && r.Metadata.UID == u.reference.UID &&
		r.Metadata.Generation == u.generation.Load() &&
		u.address == u.resolveAddress(&r.Spec) &&
		r.Status.Commands != nil && reflect.DeepEqual(r.Status.Commands.Volume, &command)
}

func (u *receiverUnit) tryVolumeResult(ctx context.Context, result VolumeResult, current func(*Receiver) bool) (bool, error) {
	r, err := GetReceiver(u.client.withContext(ctx), u.name)
	if err != nil {
		return false, err
	}
	if r.Metadata.ResourceVersion == "" || !current(r) {
		return false, nil
	}
	var previous *VolumeResult
	if r.Status.Results != nil {
		previous = r.Status.Results.Volume
	}
	same := previous != nil && previous.ID == result.ID
	if result.Result == "Started" {
		if same {
			return false, nil
		}
	} else if !same || previous.Result != "Started" {
		return false, nil
	}

	// A merge patch that omitted an empty reason would leave the
	// previous command's failure attached to this one.
	body, err := json.Marshal(map[string]any{
		"metadata": ObjectMeta{UID: r.Metadata.UID, ResourceVersion: r.Metadata.ResourceVersion},
		"status": map[string]any{
			"results": map[string]any{
				"volume": map[string]string{
					"id": result.ID, "result": result.Result, "reason": result.Reason,
				},
			},
		},
	})
	if err != nil {
		return false, err
	}
	client := u.client.withWaits(ctx)
	updated, err := memo.Written[Receiver](client.versions.receivers, u.name, func() (*Receiver, error) {
		// The memo can hold this write behind a status report while the
		// unit stops. Let an in-flight patch finish, but never start a late one.
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		answer := &Receiver{}
		return answer, client.Request(http.MethodPatch, receiverPath(u.name)+"/status", "application/merge-patch+json", body, answer)
	})
	if err != nil {
		return false, err
	}
	return current(updated) && updated.Status.Results != nil &&
		updated.Status.Results.Volume != nil && *updated.Status.Results.Volume == result, nil
}
