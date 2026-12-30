package sequencer

import (
	"encoding/hex"
	"slices"
	"testing"
)

// The bytes come from a C program that filled a struct snd_seq_event on
// amd64.
func TestControlChangeHasTheKernelsBytes(t *testing.T) {
	e := controlChange(Address{0, 1}, Address{20, 3}, 9, 123, 0x01020304)
	got := hex.EncodeToString(e.append(nil))
	want := "0a0000fd000000000000000000011403090000007b00000004030201"
	if got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestDecodeEventReadsWhatAppendWrites(t *testing.T) {
	want := controlChange(Address{128, 0}, Address{20, 3}, 15, 64, 0)
	if got := decodeEvent(want.append(nil)); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestTheFilterPassesOnlyAnnouncementsSysExAndClocks(t *testing.T) {
	filter := eventFilter()
	for kind := range 256 {
		passes := filter[kind/8]&(1<<(kind%8)) != 0
		if want := kind == 130 || slices.Contains([]int{30, 31, 32, 36}, kind) || (event{kind: uint8(kind)}).isAnnouncement(); passes != want {
			t.Errorf("event type %d: passes is %t, want %t", kind, passes, want)
		}
	}
	if !(event{kind: 60}).isAnnouncement() || (event{kind: 59}).isAnnouncement() ||
		!(event{kind: 67}).isAnnouncement() || (event{kind: 68}).isAnnouncement() {
		t.Error("the announcements are the event types from 60 to 67")
	}
}
