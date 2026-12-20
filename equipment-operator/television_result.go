package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/memo"
)

// The node rejects a command that arrived during a session or while a
// spec.power edit was pending, even if the session ends or the edit
// settles before it can write the rejection. A new session or edit
// supersedes the command.
func (tv *Television) matchesRequest(live *Television, entry string) bool {
	if live == nil || tv.commandID(entry) == "" {
		return false
	}
	same := reflect.DeepEqual(tv.powerCommand(), live.powerCommand())
	if entry == "show" {
		same = reflect.DeepEqual(tv.showCommand(), live.showCommand())
	}
	return same &&
		tv.Metadata.UID != "" && tv.Metadata.UID == live.Metadata.UID &&
		tv.Metadata.Generation == live.Metadata.Generation &&
		(sessionOf(live) == nil || reflect.DeepEqual(sessionOf(tv), sessionOf(live))) &&
		(!live.powerPending() || tv.powerPending())
}

func (n *cecNode) currentCommand(ctx context.Context, tv *Television, entry string) *Television {
	if sessionOf(tv) != nil || tv.powerPending() {
		return nil
	}
	// A newly declared Television can take precedence without changing
	// the object that holds the command.
	list, err := readTelevisions(n.client.withContext(ctx), nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "checking the power command on Television %s: %v\n", tv.Metadata.Name, err)
		return nil
	}
	live := televisionFor(list.Items, tv.bus())
	claim := live.result(entry)
	if ctx.Err() == nil && tv.matchesRequest(live, entry) &&
		claim != nil && claim.ID == tv.commandID(entry) && claim.Result == "Started" {
		return live
	}
	return nil
}

// Retry the status write alone. After an outage the adapter must be
// free to handle a newer command without repeating the CEC sequence.
func (n *cecNode) recordTVResult(ctx context.Context, tv *Television, entry string, result TelevisionPowerResult) bool {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	delay := 10 * time.Millisecond
	for ctx.Err() == nil {
		written, err := n.tryTVResult(ctx, tv, entry, result)
		if err == nil {
			return written && ctx.Err() == nil
		}
		fmt.Fprintf(os.Stderr, "recording %s result %s for command %q on Television %s: %v\n",
			entry, result.Result, result.ID, tv.Metadata.Name, err)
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

func (n *cecNode) tryTVResult(ctx context.Context, tv *Television, entry string, result TelevisionPowerResult) (bool, error) {
	name := tv.Metadata.Name
	live, err := freshTelevision(n.client.withContext(ctx), name)
	if err != nil {
		return false, err
	}
	if live.Metadata.ResourceVersion == "" || !tv.matchesRequest(live, entry) || result.ID != tv.commandID(entry) {
		return false, nil
	}
	previous := live.result(entry)
	same := previous != nil && previous.ID == result.ID
	if result.Result == "Started" {
		// A lost reply and a claim by another adapter look identical
		// on a reread. Only confirmation of our own patch permits a send.
		if same {
			return false, nil
		}
	} else if !same || previous.Result != "Started" {
		return false, nil
	}

	// A merge patch would keep the previous command's reading and
	// reason if we omitted them. Clear each absent field with null.
	fields := map[string]any{"id": result.ID, "result": result.Result, "reason": nil, "power": nil}
	if result.Reason != "" {
		fields["reason"] = result.Reason
	}
	if result.Power != "" {
		fields["power"] = result.Power
	}
	updated, err := n.patchTV(ctx, live, map[string]any{"results": map[string]any{entry: fields}})
	if err != nil {
		return false, err
	}
	stored := updated.result(entry)
	return tv.matchesRequest(updated, entry) && stored != nil && *stored == result, nil
}

func (n *cecNode) patchTV(ctx context.Context, live *Television, status map[string]any) (*Television, error) {
	name := live.Metadata.Name
	body, err := json.Marshal(map[string]any{
		"metadata": ObjectMeta{UID: live.Metadata.UID, ResourceVersion: live.Metadata.ResourceVersion},
		"status":   status,
	})
	if err != nil {
		return nil, err
	}
	// Drain a patch already on its way when the adapter stops. A patch
	// waiting behind another status writer in the memo must not start.
	client := n.client.withWaits(ctx)
	return memo.Written[Television](client.versions.televisions, name, func() (*Television, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		answer := &Television{}
		return answer, client.Request(http.MethodPatch, televisionPath(name)+"/status", "application/merge-patch+json", body, answer)
	})
}
