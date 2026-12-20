package main

import (
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

func TestTheSidecarRejectsInvalidAttemptAndClockSettings(t *testing.T) {
	cases := []struct{ attempt, want string }{{"0", "invalid " + attemptVariable}, {"12", "invalid " + playClockVariable}}
	for _, tc := range cases {
		t.Run(tc.attempt, func(t *testing.T) {
			t.Setenv(attemptVariable, tc.attempt)
			t.Setenv(playClockVariable, "invalid")
			c := &commander{}
			err := c.startPositionClock()
			mustMatch(t, err.Error(), tc.want)
		})
	}
}

func TestAnUnreadableProgressClockCannotStartOrAdvance(t *testing.T) {
	dir := t.TempDir()
	mustSucceed(t, os.Mkdir(filepath.Join(dir, "progress-clock"), 0700))
	clock := &positionClock{}
	mustFail(t, clock.start(dir, ""))
	version, err := clock.next(time.Now())
	mustFail(t, err)
	mustMatch(t, version, "")
}

func TestAnUnsavedPositionClockCancelsTheNextPlayRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bus, brokers, connected := startBus(t, 1, nil, nil)
		waitForConnect(t, connected)
		c := &commander{bus: bus, playerCommandsTopic: "commands", next: []byte(`{"request":{"id":"next"}}`)}
		c.clock.path = filepath.Join(t.TempDir(), "missing", "progress-clock")
		c.publishNext()
		mustPublishNothing(t, brokers[0])
	})
}
