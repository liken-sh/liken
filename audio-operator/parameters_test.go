package main

import (
	"strings"
	"testing"
)

func TestADeviceClassAllowsRealtimePriority(t *testing.T) {
	const allowed = `{"realtime": true}`
	cases := []struct {
		name     string
		config   string
		realtime bool
		codec    string
	}{
		{name: "no config entry"},
		{
			name:     "a class that allows it",
			config:   classEntry(allowed),
			realtime: true,
		},
		{
			name:   "a class that sets it to false",
			config: classEntry(`{"realtime": false}`),
		},
		{
			// The scheduler writes the class's entry with the names of
			// the requests that use the class.
			name:     "a class that the request uses",
			config:   configEntry(configFromClass, `"screen", "speaker"`, allowed),
			realtime: true,
		},
		{
			name:   "a class that only another request uses",
			config: configEntry(configFromClass, `"screen"`, allowed),
		},
		{
			name:   "a class with a codec and no realtime",
			config: classEntry(`{"codec": "sbc"}`),
			codec:  "sbc",
		},
		{
			name:     "a class with both in one entry",
			config:   classEntry(`{"codec": "sbc", "realtime": true}`),
			realtime: true,
			codec:    "sbc",
		},
		{
			name:     "a class with both in two entries",
			config:   classEntry(allowed) + "," + classEntry(`{"codec": "sbc"}`),
			realtime: true,
			codec:    "sbc",
		},
		{
			name:     "a claim that selects a codec for all requests",
			config:   configEntry(configFromClass, `"speaker"`, allowed) + "," + claimEntry(`{"codec": "aptx"}`),
			realtime: true,
			codec:    "aptx",
		},
		{
			name: "a claim that overrides the class's codec for the request",
			config: classEntry(`{"codec": "sbc", "realtime": true}`) + "," +
				configEntry(configFromClaim, `"speaker"`, `{"codec": "aptx"}`),
			realtime: true,
			codec:    "aptx",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			parameters, err := readClaimParameters(claimConfig(t, claimWith(testSpeakerName, c.config)))
			if err != nil {
				t.Fatalf("reading the claim's parameters: %v", err)
			}
			if got := parameters.realtime.forRequest("speaker"); got != c.realtime {
				t.Errorf("realtime = %v, want %v", got, c.realtime)
			}
			if got := parameters.codecs.forRequest("speaker"); got != c.codec {
				t.Errorf("codec = %q, want %q", got, c.codec)
			}
		})
	}
}

// Anyone who can create a claim could take the priority if one of these
// passed.
func TestOnlyADeviceClassSetsRealtime(t *testing.T) {
	cases := []struct {
		name        string
		config      string
		wantInError string
	}{
		{
			name:        "a claim that sets it",
			config:      claimEntry(`{"realtime": true}`),
			wantInError: "only a DeviceClass can set",
		},
		{
			name:        "a claim that sets it to false",
			config:      claimEntry(`{"realtime": false}`),
			wantInError: "only a DeviceClass can set",
		},
		{
			name:        "a claim that sets it beside a codec",
			config:      claimEntry(`{"codec": "sbc", "realtime": true}`),
			wantInError: "only a DeviceClass can set",
		},
		{
			name:        "a claim that repeats what its class allows",
			config:      classEntry(`{"realtime": true}`) + "," + claimEntry(`{"realtime": true}`),
			wantInError: "only a DeviceClass can set",
		},
		{
			name:        "an entry from a source that this driver does not know",
			config:      configEntry("FromElsewhere", "", `{"realtime": true}`),
			wantInError: "only a DeviceClass can set",
		},
		{
			name:        "a class whose value is not a boolean",
			config:      classEntry(`{"realtime": "yes"}`),
			wantInError: `not true or false: "yes"`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := readClaimParameters(claimConfig(t, claimWith(testSpeakerName, c.config)))
			if err == nil {
				t.Fatal("readClaimParameters returned no error, want a refusal of the parameters")
			}
			if !strings.Contains(err.Error(), c.wantInError) {
				t.Errorf("error = %q, want it to contain %q", err, c.wantInError)
			}
		})
	}
}
