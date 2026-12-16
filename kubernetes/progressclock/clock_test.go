package progressclock

import (
	"strings"
	"testing"
	"time"
)

func TestHandoffAcrossSkewAndRewind(t *testing.T) {
	var player, browser Clock
	now := time.Unix(100, 0)
	first := player.Next(now)
	rewind := player.Next(now.Add(-time.Second))
	browser.Observe(rewind)
	clear := browser.Next(now.Add(-2 * time.Second))
	player.Observe(clear)
	player.Observe(first)
	next := player.Next(now.Add(-time.Second))
	if !(first < rewind && rewind < clear && clear < next && Time(next).Equal(now)) {
		t.Fatal(first, rewind, clear, next)
	}
}

func TestRestartAfterReservedRange(t *testing.T) {
	var c Clock
	c.Observe("0000000000002710ffffffff" + strings.Repeat("a", 32))
	if got := c.Next(time.UnixMilli(9000)); !strings.HasPrefix(got, "000000000000271100000000") {
		t.Fatal(got)
	}
}

func TestHistoricalIdentity(t *testing.T) {
	at := time.UnixMilli(10000)
	a := Historical(at, "event")
	if !Acceptable(a, at) || a != Historical(at, "event") || a == Historical(at, "other") || Acceptable(a, at.Add(-time.Hour)) {
		t.Fatal(a)
	}
}
func TestRejectInvalid(t *testing.T) {
	var c Clock
	c.Observe("bad")
	if Valid("") || Valid(strings.Repeat("f", 56)) || Valid(strings.Repeat("G", 56)) || !Time("invalid").IsZero() {
		t.Fatal("accepted invalid clock")
	}
}

func TestHistoricalSubmillisecondOrder(t *testing.T) {
	at := time.UnixMilli(10000)
	if Historical(at, "a") >= Historical(at.Add(time.Microsecond), "b") {
		t.Fatal("lost the order within a millisecond")
	}
}
