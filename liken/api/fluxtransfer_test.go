package api

import "testing"

func TestFluxSyncTransferIDs(t *testing.T) {
	for _, tc := range []struct {
		id    string
		valid bool
	}{
		{"00112233-4455-6677-8899-aabbccddeeff", true},
		{"", false},
		{"00112233-4455-6677-8899-AABBCCDDEEFF", false},
		{"00112233-4455-6677-8899-aabbccddeeff\n", false},
		{"00112233445566778899aabbccddeeff", false},
	} {
		if SyncTransferIDValid(tc.id) != tc.valid {
			t.Errorf("wrong validation result for %q", tc.id)
		}
	}
}
