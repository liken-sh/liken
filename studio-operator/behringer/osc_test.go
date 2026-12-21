package behringer

import (
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/liken-sh/liken/studio-operator/behringer/behringertest"
)

// The driver's encoder makes only queries, for every query that the
// package defines. The fake's check reads the bytes with code of its own.
func TestEveryQueryEncodesWithoutAnArgument(t *testing.T) {
	queries := []query{identify, subscribe}
	for _, m := range models {
		queries = append(queries, m.settings()...)
	}
	for _, q := range queries {
		if violation := behringertest.Violation(encode(q)); violation != "" {
			t.Errorf("encode(%s): %s", q, violation)
		}
	}
}

func TestDecodeReadsAMessage(t *testing.T) {
	cases := []struct {
		name   string
		packet string
		want   message
	}{
		{"no arguments", "/xremote\x00\x00\x00\x00,\x00\x00\x00", message{address: "/xremote"}},
		{"a string", "/n\x00\x00,s\x00\x00Kick\x00\x00\x00\x00", message{"/n", []any{"Kick"}}},
		{"an empty string and an integer", "/n\x00\x00,si\x00\x00\x00\x00\x00\xff\xff\xff\xff", message{"/n", []any{"", int32(-1)}}},
		{"a float", "/n\x00\x00,f\x00\x00\x3f\x00\x00\x00", message{"/n", []any{float32(0.5)}}},
		{"a blob and an integer", "/n\x00\x00,bi\x00\x00\x00\x00\x01\x07\x00\x00\x00\x00\x00\x00\x02", message{"/n", []any{[]byte{7}, int32(2)}}},
		{"a last string with no padding", "/n\x00\x00,s\x00\x00Kick\x00", message{"/n", []any{"Kick"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := decode([]byte(c.packet))
			if err != nil || !reflect.DeepEqual(got, c.want) {
				t.Errorf("decode = %+v, %v, want %+v", got, err, c.want)
			}
		})
	}
}

func TestDecodeReportsWhatItCannotRead(t *testing.T) {
	cases := []struct {
		name, packet, address, want string
	}{
		{"nothing", "", "", "reading the address"},
		{"no terminating zero", "/name", "", "reading the address"},
		{"no type tags", "/n\x00\x00", "/n", "reading the type tags"},
		{"tags with no comma", "/n\x00\x00s\x00\x00\x00", "/n", "starts with a comma"},
		{"a string cut short", "/n\x00\x00,s\x00\x00Ki", "/n", `argument 1 of ",s"`},
		{"an integer cut short", "/n\x00\x00,i\x00\x00\x00\x00", "/n", "2 bytes left, want 4"},
		{"a blob with no size", "/n\x00\x00,b\x00\x00", "/n", "0 bytes left, want 4 for the size"},
		{"a blob longer than the packet", "/n\x00\x00,b\x00\x00\xff\xff\xff\xff\x01", "/n", "1 are left"},
		{"an unknown type", "/n\x00\x00,T\x00\x00", "/n", "not one of"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := decode([]byte(c.packet))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("decode returned the error %v, want one that contains %q", err, c.want)
			}
			if got.address != c.address || got.arguments != nil {
				t.Errorf("decode = %+v, want the address %q and no arguments", got, c.address)
			}
		})
	}
}

// Whatever a packet has, the driver doesn't panic on it, and the text
// that it takes from it can be written to the status as JSON.
func FuzzDecode(f *testing.F) {
	f.Add([]byte("/xinfo\x00\x00,ssb\x00\x00\x00\x00a\x00\x00\x00\x00\x00\x00\x01x"))
	f.Add([]byte("/ch/01/config/name\x00\x00,s\x00\x00Caf\xe9\x00\x00\x00\x00"))
	f.Fuzz(func(t *testing.T, packet []byte) {
		m, _ := decode(packet)
		_, _ = parseIdentity(m.arguments)
		for _, q := range models["XR18"].settings() {
			if parsed, err := parse(q, m.arguments); err == nil && !utf8.ValidString(parsed.text) {
				t.Errorf("%s has the text %q, want valid UTF-8", q, parsed.text)
			}
		}
	})
}
