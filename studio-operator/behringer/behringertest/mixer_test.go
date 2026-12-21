package behringertest

import (
	"strings"
	"testing"
)

// Each case is a packet that a driver could send by mistake, or a query
// that it may send. The bytes are literal, so the test doesn't depend on
// an encoder.
func TestViolationAllowsOnlyQueriesOnTheAllowlist(t *testing.T) {
	cases := []struct {
		name   string
		packet string
		want   string
	}{
		{"an identify query", "/xinfo\x00\x00,\x00\x00\x00", ""},
		{"a subscription", "/xremote\x00\x00\x00\x00,\x00\x00\x00", ""},
		{"a query of an input name", "/ch/16/config/name\x00\x00,\x00\x00\x00", ""},
		{"a query of a USB tap", "/routing/usb/18/pos\x00,\x00\x00\x00", ""},
		{"a new input name", "/ch/01/config/name\x00\x00,s\x00\x00Kick\x00\x00\x00\x00", "no arguments"},
		{"a new USB signal", "/routing/usb/01/src\x00,i\x00\x00\x00\x00\x00\x05", "no arguments"},
		{"a query of a fader", "/ch/01/mix/fader\x00\x00\x00\x00,\x00\x00\x00", "not on the allowlist"},
		{"an input past the last", "/ch/17/config/name\x00\x00,\x00\x00\x00", "not on the allowlist"},
		{"a mixer reset", "/-action/initall\x00\x00\x00\x00,\x00\x00\x00", "not on the allowlist"},
		{"two messages in one packet", "/xinfo\x00\x00,\x00\x00\x00/xinfo\x00\x00,\x00\x00\x00", "no arguments"},
		{"bytes with no zero", "/xinfo", "no terminated address"},
		{"nothing", "", "no terminated address"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Violation([]byte(c.packet))
			if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
				t.Errorf("Violation = %q, want %q", got, c.want)
			}
		})
	}
}
