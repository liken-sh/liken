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

// Like memo.SettleStatus, but three writers share the status. Patch
// only what changed, including explicit deletions when a reading
// disappears. The version guards the list of conditions, which a merge
// patch replaces as a whole. After a conflict, apply must check again
// that this is still the right instrument before it changes anything.
func patchSynthesizer(client *apiclient.Client, versions *memo.Versions, manager string, item *synthesizerObject, apply func(*synthesizerObject) bool) (bool, error) {
	name := item.Metadata.Name
	path := synthesizerPath(name)
	write := func() (bool, error) {
		before, err := json.Marshal(item.Status)
		if err != nil {
			return false, err
		}
		if !apply(item) {
			return false, nil
		}
		after, err := json.Marshal(item.Status)
		if err != nil {
			return false, err
		}
		patch, err := jsonpatch.CreateMergePatch(before, after)
		if err != nil {
			return false, err
		}
		body, err := json.Marshal(map[string]any{
			"metadata": map[string]string{"uid": item.Metadata.UID, "resourceVersion": item.Metadata.ResourceVersion},
			"status":   json.RawMessage(patch),
		})
		if err != nil {
			return false, err
		}
		updated, err := memo.Written[synthesizerObject](versions, name, func() (*synthesizerObject, error) {
			answer := new(synthesizerObject)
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
	current, err := memo.ReadFresh[synthesizerObject](client, versions, name, path)
	if err != nil {
		return false, err
	}
	*item = *current
	return write()
}
