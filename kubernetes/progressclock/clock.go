// Package progressclock orders playback observations across screens and players.
// Only a new observation advances the clock. A retry or a final status carries
// the original version, even if its delivery took minutes.
package progressclock

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"sync"
	"time"
)

// The fixed widths give SQLite, Go and Rust the same byte order. A JSON
// number would lose low bits in clients that decode numbers as float64.
const width = 16 + 8 + 32

// Valid accepts canonical versions whose milliseconds fit an RFC 3339 date.
func Valid(v string) bool {
	if len(v) != width || v[:16] > "0000e677d21fdbff" {
		return false
	}
	for i := range v {
		b := v[i]
		if !(b >= '0' && b <= '9' || b >= 'a' && b <= 'f') {
			return false
		}
	}
	return true
}

// Time is the physical component of v, or the zero time for malformed input.
func Time(v string) time.Time {
	if !Valid(v) {
		return time.Time{}
	}
	ms, _ := strconv.ParseInt(v[:16], 16, 64)
	return time.UnixMilli(ms).UTC()
}

// Acceptable bounds the effect of a clock that jumped ahead. Old events
// can still arrive during recovery and must retain their original times.
func Acceptable(v string, now time.Time) bool {
	at := Time(v)
	return !at.IsZero() && !at.After(now.Add(5*time.Minute))
}

// Historical identifies an external observation on repeated imports.
func Historical(at time.Time, identity string) string {
	digest := sha256.Sum256([]byte(identity))
	// Preserve submillisecond order among imports without inventing logical ticks.
	return fmt.Sprintf("%016x00000000%05x%s", at.UnixMilli(), at.Nanosecond()%1000000, hex.EncodeToString(digest[:14])[:27])
}

// Clock holds the greatest observed hybrid time. Its zero value is ready
// for use. Each writer gets a random identity to break concurrent ties.
type Clock struct {
	mu     sync.Mutex
	last   string
	origin string
}

// Observe advances the lower bound for the next local action.
func (c *Clock) Observe(v string) {
	if !Valid(v) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.last = max(c.last, v)
}

// Next timestamps one new action after all actions observed so far.
func (c *Clock) Next(now time.Time) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.origin == "" {
		var id [16]byte
		rand.Read(id[:])
		c.origin = hex.EncodeToString(id[:])
	}
	ms := now.UnixMilli()
	var counter uint32
	if c.last != "" && ms <= Time(c.last).UnixMilli() {
		ms = Time(c.last).UnixMilli()
		last, _ := strconv.ParseUint(c.last[16:24], 16, 32)
		counter = uint32(last + 1)
		if counter == 0 {
			ms++
		}
	}
	c.last = fmt.Sprintf("%016x%08x%s", ms, counter, c.origin)
	return c.last
}
