package reads

import (
	"encoding/json"
	"math"
	"testing"
)

func TestValue(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   any
		json string
		text string
		some bool
	}{
		{"null", nil, `null`, "", false},
		{"an integer", int64(7), `7`, "7", true},
		{"the largest integer", int64(math.MaxInt64), `9223372036854775807`, "9223372036854775807", true},
		{"the smallest integer", int64(math.MinInt64), `-9223372036854775808`, "-9223372036854775808", true},
		{"a whole real number", 1.0, `1.0`, "1.0", true},
		{"a real number", 0.1, `0.1`, "0.1", true},
		{"a large real number", 1e300, `1e+300`, "1e+300", true},
		{"infinity", math.Inf(1), `{"real":"+Inf"}`, "+Inf", true},
		{"minus infinity", math.Inf(-1), `{"real":"-Inf"}`, "-Inf", true},
		{"a text", "a <b> \"é\"\n", `"a <b> \"é\"\n"`, "a <b> \"é\"\n", true},
		{"an empty text", "", `""`, "", true},
		{"a text that looks like an object", `{"blob":"00"}`, `"{\"blob\":\"00\"}"`, `{"blob":"00"}`, true},
		{"a text that is not UTF-8", "a\xff", `{"text":"61ff"}`, "a\xff", true},
		{"a blob", []byte{0, 0xff}, `{"blob":"00ff"}`, "x'00ff'", true},
		{"an empty blob", []byte{}, `{"blob":""}`, "x''", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Value(tc.in)
			if string(got) != tc.json || !json.Valid(got) {
				t.Errorf("the JSON is %s, want %s", got, tc.json)
			}
			text, some, err := Text(got)
			if text != tc.text || some != tc.some || err != nil {
				t.Errorf("the text is %q, %v, %v, want %q, %v", text, some, err, tc.text, tc.some)
			}
		})
	}
}

func TestTextRefusesWhatIsNoValue(t *testing.T) {
	for _, value := range []string{``, `"a`, `{"blob":1}`, `{"text":"0"}`} {
		if text, _, err := Text(json.RawMessage(value)); err == nil {
			t.Errorf("%q gives %q, want an error", value, text)
		}
	}
}
