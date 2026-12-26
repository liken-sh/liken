package sequencer

import "testing"

func TestParseAddressReadsWhatStringWrites(t *testing.T) {
	want := Address{Client: 129, Port: 3}
	got, err := ParseAddress(want.String())
	if err != nil || got != want {
		t.Errorf("got %v, %v, want %v", got, err, want)
	}
}

func TestParseAddressRefusesOtherText(t *testing.T) {
	for _, text := range []string{"", "20", "20:", ":0", "256:0", "20:0:1", "MPK:0", "-1:0"} {
		t.Run(text, func(t *testing.T) {
			if got, err := ParseAddress(text); err == nil {
				t.Errorf("got %v, want an error", got)
			}
		})
	}
}
