package main

import (
	"encoding/json"
	"net/http"

	jsonpatch "gopkg.in/evanphx/json-patch.v4"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/memo"
)

const (
	matcherManager = component + "-matcher"
	nodeManager    = component + "-node"
)

func patchSynthesizer(client *apiclient.Client, versions *memo.Versions, manager string, item *synthesizerObject, apply func(*synthesizerObject) bool) (bool, error) {
	return patchStatus(client, versions, manager, synthesizerPath(item.Metadata.Name), item, apply)
}

// patchStatus is like memo.SettleStatus, for a status that several
// writers share. Patch only what changed, including explicit deletions
// when a reading disappears. The version guards the list of conditions,
// which a merge patch replaces as a whole. After a conflict, apply must
// check again that this is still the right object before it changes
// anything.
func patchStatus[T any, P memo.Object[T]](client *apiclient.Client, versions *memo.Versions, manager, path string, item *T, apply func(*T) bool) (bool, error) {
	name := P(item).GetObjectMeta().GetName()
	write := func() (bool, error) {
		before, err := partOf(item)
		if err != nil {
			return false, err
		}
		if !apply(item) {
			return false, nil
		}
		after, err := partOf(item)
		if err != nil {
			return false, err
		}
		patch, err := jsonpatch.CreateMergePatch(before.Status, after.Status)
		if err != nil {
			return false, err
		}
		body, err := json.Marshal(map[string]any{
			"metadata": map[string]string{"uid": before.Metadata.UID, "resourceVersion": before.Metadata.ResourceVersion},
			"status":   json.RawMessage(patch),
		})
		if err != nil {
			return false, err
		}
		updated, err := memo.Written[T, P](versions, name, func() (*T, error) {
			answer := new(T)
			return answer, client.Request(http.MethodPatch, path+"/status?fieldManager="+manager, "application/merge-patch+json", body, answer)
		})
		if err != nil {
			return false, err
		}
		*item = *updated
		return true, nil
	}
	written, err := write()
	if !apiclient.Stale(err) {
		return written, err
	}
	current, err := memo.ReadFresh[T, P](client, versions, name, path)
	if err != nil {
		return false, err
	}
	*item = *current
	return write()
}

// patched is the part of an object that a status patch needs.
type patched struct {
	Metadata metadata        `json:"metadata"`
	Status   json.RawMessage `json:"status"`
}

func partOf(item any) (patched, error) {
	part := patched{Status: json.RawMessage("{}")}
	body, err := json.Marshal(item)
	if err != nil {
		return part, err
	}
	return part, json.Unmarshal(body, &part)
}
