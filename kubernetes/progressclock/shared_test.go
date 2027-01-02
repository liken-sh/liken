package progressclock

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

// The Rust crate progress-clock has the same rules, and both read these cases.
const shared = "../../progress-clock/testdata/"

func readCases[T any](t *testing.T, name string) []T {
	t.Helper()
	text, err := os.ReadFile(shared + name)
	if err != nil {
		t.Fatal(err)
	}
	var cases []T
	if err := json.Unmarshal(text, &cases); err != nil {
		t.Fatal(err)
	}
	return cases
}

type versionCase struct {
	Text       string `json:"text"`
	Now        int64  `json:"now"`
	Valid      bool   `json:"valid"`
	Acceptable bool   `json:"acceptable"`
	// The time of the version, and nothing for a text that is no version.
	Millis *int64 `json:"millis"`
}

func TestSharedVersions(t *testing.T) {
	for _, c := range readCases[versionCase](t, "versions.json") {
		if Valid(c.Text) != c.Valid || Acceptable(c.Text, time.UnixMilli(c.Now)) != c.Acceptable {
			t.Errorf("%q at %d: valid %t, acceptable %t", c.Text, c.Now, Valid(c.Text), Acceptable(c.Text, time.UnixMilli(c.Now)))
		}
		if c.Millis != nil && Time(c.Text).UnixMilli() != *c.Millis {
			t.Errorf("%q is at %d, want %d", c.Text, Time(c.Text).UnixMilli(), *c.Millis)
		}
	}
}

type historicalCase struct {
	Seconds  int64  `json:"seconds"`
	Nanos    int64  `json:"nanos"`
	Identity string `json:"identity"`
	Version  string `json:"version"`
}

func TestSharedHistorical(t *testing.T) {
	for _, c := range readCases[historicalCase](t, "historical.json") {
		if got := Historical(time.Unix(c.Seconds, c.Nanos), c.Identity); got != c.Version {
			t.Errorf("%+v: got %s", c, got)
		}
	}
}

type clockRun struct {
	Origin string `json:"origin"`
	Steps  []struct {
		Observe string `json:"observe,omitempty"`
		Now     int64  `json:"now,omitempty"`
		Version string `json:"version,omitempty"`
	} `json:"steps"`
}

func TestSharedClock(t *testing.T) {
	for _, run := range readCases[clockRun](t, "clock.json") {
		clock := Clock{origin: run.Origin}
		for _, step := range run.Steps {
			if step.Observe != "" {
				clock.Observe(step.Observe)
				continue
			}
			if got := clock.Next(time.UnixMilli(step.Now)); got != step.Version {
				t.Errorf("%+v: got %s", step, got)
			}
		}
	}
}
