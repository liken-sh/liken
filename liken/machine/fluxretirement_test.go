package machine

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFluxSyncTransferFact(t *testing.T) {
	tree := FactsTree{Dir: t.TempDir()}
	if ack, err := tree.ReadFluxSyncTransfer(); err != nil || ack != nil {
		t.Fatalf("on an ordinary boot got %v, %v", ack, err)
	}
	want := FluxSyncAck{ID: "00112233-4455-6677-8899-aabbccddeeff", BootID: "current-boot"}
	if err := tree.WriteFluxSyncTransfer(want); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(tree.Dir, "fluxSyncTransfer"))
	if err != nil || string(raw) != "{\"id\":\"00112233-4455-6677-8899-aabbccddeeff\",\"bootID\":\"current-boot\"}\n" {
		t.Fatalf("unexpected transfer fact %q, %v", raw, err)
	}
	if got, err := tree.ReadFluxSyncTransfer(); err != nil || got == nil || *got != want {
		t.Fatalf("got %v, %v, want %v", got, err, want)
	}
}

func TestFluxSyncTransferRejectsAnIncompleteFact(t *testing.T) {
	tree := FactsTree{Dir: t.TempDir()}
	for _, data := range []string{"", "{", "null", `{"id":"test"}`, `{"bootID":"current"}`} {
		if err := os.WriteFile(filepath.Join(tree.Dir, "fluxSyncTransfer"), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
		if ack, err := tree.ReadFluxSyncTransfer(); ack != nil || err == nil {
			t.Errorf("accepted %q as %v", data, ack)
		}
	}
}

func TestFluxRetirementMarker(t *testing.T) {
	dir := t.TempDir()
	if got, err := ReadFluxRetirement(dir); err != nil || got != "" {
		t.Fatalf("ordinary host read %q, %v", got, err)
	}
	const id = "00112233-4455-6677-8899-aabbccddeeff"
	for _, tc := range []struct{ data, want string }{
		{"", ""},
		{"broken\n", ""},
		{id + "\n\n", ""},
		{id + "\n", id},
	} {
		if err := os.WriteFile(filepath.Join(dir, FluxSyncRetiredFile), []byte(tc.data), 0o644); err != nil {
			t.Fatal(err)
		}
		if got, err := ReadFluxRetirement(dir); got != tc.want || (err == nil) != (tc.want != "") {
			t.Errorf("marker %q read %q, %v", tc.data, got, err)
		}
	}
}
