package cluster

import (
	"encoding/json"
	"testing"
)

func TestAnOperatorPreservesTheTransferAcrossStatusWrites(t *testing.T) {
	var status ClusterStatus
	const record = `{"fluxSyncTransfer":{"approvedID":"a","activeID":"a","adoptedID":"a","protocol":"1","podUID":"pod"}}`
	if err := json.Unmarshal([]byte(record), &status); err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		Transfer map[string]string `json:"fluxSyncTransfer"`
	}
	if err := json.Unmarshal(body, &saved); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"approvedID", "activeID", "adoptedID", "protocol", "podUID"} {
		if saved.Transfer[name] == "" {
			t.Errorf("lost %s in %s", name, body)
		}
	}
}

func TestFluxSyncDecisionsAreConsistentForOneRequest(t *testing.T) {
	const id = "00112233-4455-6677-8899-aabbccddeeff"
	for _, tc := range []struct {
		name   string
		status FluxSyncTransferStatus
		want   bool
	}{
		{"requested", FluxSyncTransferStatus{}, true},
		{"approved", FluxSyncTransferStatus{ApprovedID: id}, true},
		{"active", FluxSyncTransferStatus{ApprovedID: id, ActiveID: id}, true},
		{"adopted", FluxSyncTransferStatus{ApprovedID: id, ActiveID: id, AdoptedID: id}, true},
		{"another approval", FluxSyncTransferStatus{ApprovedID: "other"}, false},
		{"no approval", FluxSyncTransferStatus{ActiveID: id}, false},
		{"another activation", FluxSyncTransferStatus{ApprovedID: id, ActiveID: "other"}, false},
		{"no activation", FluxSyncTransferStatus{ApprovedID: id, AdoptedID: id}, false},
		{"another adoption", FluxSyncTransferStatus{ApprovedID: id, ActiveID: id, AdoptedID: "other"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.status.Consistent(id); got != tc.want {
				t.Errorf("consistent = %t, want %t", got, tc.want)
			}
		})
	}
}
