package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/memo"
)

// Clients patch commands independently of the operator's observations.
// The sender records its results separately so an observation cannot
// clear a command or overwrite a newer result.
type ReceiverCommands struct {
	Route  *ReceiverRouteCommand  `json:"route,omitempty"`
	Volume *ReceiverVolumeCommand `json:"volume,omitempty"`
}

type ReceiverResults struct {
	Route  *ReceiverCommandResult `json:"route,omitempty"`
	Volume *ReceiverCommandResult `json:"volume,omitempty"`
}

type ReceiverCommandResult struct {
	ID     string `json:"id"`
	Result string `json:"result"`
	Reason string `json:"reason,omitempty"`
}

// Retry only the status write. A long outage must leave the queue free
// to handle a newer command.
func (u *receiverUnit) recordCommandResult(ctx context.Context, entry string, result ReceiverCommandResult, current func(*Receiver) bool) bool {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	delay := 10 * time.Millisecond
	for ctx.Err() == nil {
		written, err := u.tryCommandResult(ctx, entry, result, current)
		if err == nil {
			return written && ctx.Err() == nil
		}
		u.log.printf("recording %s result %s for %s: %v", entry, result.Result, result.ID, err)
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

func (u *receiverUnit) tryCommandResult(ctx context.Context, entry string, result ReceiverCommandResult, current func(*Receiver) bool) (bool, error) {
	r, err := GetReceiver(u.client.withContext(ctx), u.name)
	if err != nil {
		return false, err
	}
	if r.Metadata.ResourceVersion == "" || !current(r) {
		return false, nil
	}
	previous := r.Status.Results.entry(entry)
	same := previous != nil && previous.ID == result.ID
	switch {
	case result.Result == "Started":
		if same {
			return false, nil
		}
	case same:
		if previous.Result != "Started" {
			return false, nil
		}
	case entry != "volume":
		// A route records Started before it sends. A volume command
		// does not, so that the write cannot delay a held key.
		return false, nil
	}

	// A merge patch that omitted an empty reason would leave the
	// previous command's failure attached to this one.
	body, err := json.Marshal(map[string]any{
		"metadata": ObjectMeta{UID: r.Metadata.UID, ResourceVersion: r.Metadata.ResourceVersion},
		"status": map[string]any{
			"results": map[string]any{
				entry: map[string]string{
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
	stored := updated.Status.Results.entry(entry)
	return current(updated) && stored != nil && *stored == result, nil
}

func (r *ReceiverResults) entry(name string) *ReceiverCommandResult {
	if r == nil {
		return nil
	}
	switch name {
	case "volume":
		return r.Volume
	case "route":
		return r.Route
	}
	return nil
}
