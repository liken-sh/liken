package behringer

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"slices"
	"testing"
)

// The screen of recording-operator reads the same packets in Rust, so both sides
// check their answers against testdata/levels.json
// (recording-operator/control/src/feeds/meters).
func TestTheLevelsOfTheSharedPackets(t *testing.T) {
	body, err := os.ReadFile("testdata/levels.json")
	if err != nil {
		t.Fatal(err)
	}
	var shared struct {
		Request string   `json:"request"`
		Places  []string `json:"places"`
		Packets []struct {
			Name   string    `json:"name"`
			Packet string    `json:"packet"`
			Levels []float64 `json:"levels"`
		} `json:"packets"`
	}
	if err := json.Unmarshal(body, &shared); err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(levelRequest); got != shared.Request {
		t.Errorf("the request is %s, want %s", got, shared.Request)
	}
	if !slices.Equal(signals, shared.Places) {
		t.Errorf("the signals are %v, want %v", signals, shared.Places)
	}
	for _, c := range shared.Packets {
		t.Run(c.Name, func(t *testing.T) {
			packet, err := hex.DecodeString(c.Packet)
			if err != nil {
				t.Fatal(err)
			}
			levels, isBank := parseLevels(packet)
			if isBank != (c.Levels != nil) || !slices.Equal(levels, c.Levels) {
				t.Errorf("got the levels %v, %v, want %v", levels, isBank, c.Levels)
			}
		})
	}
}
