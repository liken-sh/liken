package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/liken-sh/liken/kubernetes/progressclock"
)

const (
	clockAnnotation   = "media.liken.sh/clock"
	playClockVariable = "MEDIA_PLAY_CLOCK"
	playUIDVariable   = "MEDIA_PLAY_UID"
	attemptVariable   = "MEDIA_PLAY_ATTEMPT"
)

// A command container can restart while mpv keeps playing. Before using
// a range of times, save its upper bound on the pod's IPC volume. Only
// a restart observes the reservation. During playback the clock follows
// the actual observations, without writing a file for every frame.
type positionClock struct {
	clock   progressclock.Clock
	path    string
	through string
}

func (p *positionClock) start(dir, seed string) error {
	p.path = filepath.Join(dir, "progress-clock")
	if seed != "" {
		if !progressclock.Acceptable(seed, time.Now()) {
			return fmt.Errorf("invalid %s", playClockVariable)
		}
		p.clock.Observe(seed)
	}
	held, err := os.ReadFile(p.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !progressclock.Acceptable(string(held), time.Now()) {
		return errors.New("invalid saved progress clock")
	}
	p.clock.Observe(string(held))
	return nil
}

// The caller holds reportMutex. A failed reservation must not issue a
// version that a restarted sidecar could then run behind.
func (p *positionClock) next(now time.Time) (string, error) {
	version := p.clock.Next(now)
	if p.path == "" || version <= p.through {
		return version, nil
	}
	// Reserve through the last logical tick of the minute ahead.
	// If the seed is later, reserve just the rest of its millisecond.
	limit := max(now.Add(time.Minute).UnixMilli(), progressclock.Time(version).UnixMilli())
	through := fmt.Sprintf("%016x%s%s", limit, "ffffffff", version[24:])
	f, err := os.CreateTemp(filepath.Dir(p.path), ".progress-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(through)
	err = errors.Join(err, f.Close())
	if err != nil {
		return "", err
	}
	if err = os.Rename(f.Name(), p.path); err != nil {
		return "", err
	}
	p.through = through
	return version, nil
}

func (c *commander) startPositionClock() error {
	c.playUID = os.Getenv(playUIDVariable)
	if attempt := os.Getenv(attemptVariable); attempt != "" {
		n, err := strconv.ParseInt(attempt, 10, 64)
		if err != nil || n < 1 {
			return fmt.Errorf("invalid %s", attemptVariable)
		}
		c.attempt = n
	}
	return c.clock.start(ipcMountPath, os.Getenv(playClockVariable))
}
