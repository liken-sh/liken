package main

import (
	"fmt"
	"testing"
)

func TestARefusedStatusOfASongHasNoNameInTheLog(t *testing.T) {
	t.Parallel()
	err := withoutNames(422, fmt.Errorf("PUT /songs/x/status: 422: hunter2"))
	if got, want := err.Error(), "the API server answered 422 Unprocessable Entity"; got != want {
		t.Errorf("the error is %q, want %q", got, want)
	}
	if err := withoutNames(200, nil); err != nil {
		t.Errorf("the error is %v, want none", err)
	}
}
