package indi

import (
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func TestXMLTextReplacesWhatADecoderRefuses(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"valid text passes", "25°C ±1 ✓", "25°C ±1 ✓"},
		{"a Latin-1 byte is replaced", "25\xb0C", "25�C"},
		{"a character cut off at the end is replaced", "25\xc2", "25�"},
		{"a control character is replaced", "V1.2\x01", "V1.2�"},
		{"a noncharacter is replaced", "V1.2\uffff", "V1.2�"},
		{"a tab and line ends pass", "a\tb\r\nc", "a\tb\r\nc"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Reading one byte at a time splits every multi-byte character.
			got, err := io.ReadAll(&xmlText{from: iotest.OneByteReader(strings.NewReader(c.in))})
			if err != nil {
				t.Fatalf("reading through xmlText: %v", err)
			}
			if string(got) != c.want {
				t.Errorf("read %q, want %q", got, c.want)
			}
		})
	}
}
