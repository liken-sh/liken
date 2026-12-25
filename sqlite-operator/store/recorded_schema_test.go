package store

import (
	"context"
	"errors"
	"testing"
)

// The end of the agent says nothing about the recorded schema, so the copy must not
// take another one because of it.
func TestTheEndOfTheAgentIsNoContradiction(t *testing.T) {
	t.Parallel()
	s := openStore(t, t.TempDir(), small)
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := recordedSchema(ended, s.writer, nil, true); err == nil || errors.Is(err, errContradiction) || errors.Is(err, ErrDamaged) {
		t.Errorf("got the error %v, want only the end of the context", err)
	}
}
