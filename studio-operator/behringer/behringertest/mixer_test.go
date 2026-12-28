package behringertest

import (
	"strings"
	"testing"
)

// Each case is a packet that a driver could send by mistake, or one
// that it may send. The bytes are literal, so the test doesn't depend on
// an encoder.
func TestViolationAllowsOnlyQueriesAndMutes(t *testing.T) {
	cases := []struct {
		name   string
		packet string
		want   string
	}{
		{"an identify query", "/xinfo\x00\x00,\x00\x00\x00", ""},
		{"a subscription", "/xremote\x00\x00\x00\x00,\x00\x00\x00", ""},
		{"a query of an input name", "/ch/16/config/name\x00\x00,\x00\x00\x00", ""},
		{"a query of a USB tap", "/routing/usb/18/pos\x00,\x00\x00\x00", ""},
		{"a query of a return switch", "/ch/16/preamp/rtnsw\x00,\x00\x00\x00", ""},
		{"a query of a return's source", "/ch/01/config/rtnsrc\x00\x00\x00\x00,\x00\x00\x00", ""},
		{"a query of the aux mute", "/rtn/aux/mix/on\x00,\x00\x00\x00", ""},
		{"a query of the aux name", "/rtn/aux/config/name\x00\x00\x00\x00,\x00\x00\x00", ""},
		{"a new return switch", "/ch/16/preamp/rtnsw\x00,i\x00\x00\x00\x00\x00\x01", "no arguments"},
		{"a mute of the aux input", "/rtn/aux/mix/on\x00,i\x00\x00\x00\x00\x00\x00", ""},
		{"the end of a mute of the aux input", "/rtn/aux/mix/on\x00,i\x00\x00\x00\x00\x00\x01", ""},
		{"a query of the aux switch", "/rtn/aux/preamp/rtnsw\x00\x00\x00,\x00\x00\x00", "not on the allowlist"},
		{"a query of a gain", "/headamp/07/gain\x00\x00\x00\x00,\x00\x00\x00", ""},
		{"the request for levels", "/meters\x00,s\x00\x00/meters/1\x00\x00\x00", ""},
		{"a request for another bank", "/meters\x00,s\x00\x00/meters/5\x00\x00\x00", "not on the allowlist"},
		{"a request for levels with a channel", "/meters\x00,si\x00/meters/1\x00\x00\x00\x00\x00\x00\x07", "not on the allowlist"},
		{"a new gain", "/headamp/07/gain\x00\x00\x00\x00,f\x00\x00\x00\x00\x00\x00", "no arguments"},
		{"a mute", "/ch/07/mix/on\x00\x00\x00,i\x00\x00\x00\x00\x00\x00", ""},
		{"the end of a mute", "/ch/16/mix/on\x00\x00\x00,i\x00\x00\x00\x00\x00\x01", ""},
		{"a mute with another number", "/ch/07/mix/on\x00\x00\x00,i\x00\x00\x00\x00\x00\x02", "no arguments"},
		{"a mute with a float", "/ch/07/mix/on\x00\x00\x00,f\x00\x00\x00\x00\x00\x00", "no arguments"},
		{"a mute with two numbers", "/ch/07/mix/on\x00\x00\x00,ii\x00\x00\x00\x00\x00\x00\x00\x00\x00", "no arguments"},
		{"a mute past the last input", "/ch/17/mix/on\x00\x00\x00,i\x00\x00\x00\x00\x00\x00", "not on the allowlist"},
		{"a mute of the main mix", "/lr/mix/on\x00\x00,i\x00\x00\x00\x00\x00\x00", "not on the allowlist"},
		{"a new fader", "/ch/07/mix/fader\x00\x00\x00\x00,f\x00\x00\x00\x00\x00\x00", "no arguments"},
		{"a new input name", "/ch/01/config/name\x00\x00,s\x00\x00Kick\x00\x00\x00\x00", "no arguments"},
		{"a new USB signal", "/routing/usb/01/src\x00,i\x00\x00\x00\x00\x00\x05", "no arguments"},
		{"a query of a pan", "/ch/01/mix/pan\x00\x00,\x00\x00\x00", "not on the allowlist"},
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
