// Package roland reads and selects sounds on a JV-2080 over MIDI System Exclusive.
package roland

import (
	"fmt"
	"strings"
)

// State is a snapshot of the settings that affect the current sound.
// DeviceID comes from the Identity reply, before System Common is available.
type State struct {
	DeviceID  int       `json:"-"`
	Mode      string    `json:"mode,omitempty"`
	Selection *Sound    `json:"selection,omitempty"`
	Parts     []Part    `json:"parts,omitempty"`
	Roland    *Settings `json:"roland,omitempty"`
}

// Sound uses the numbering on the display. Only a Patch mode selection
// carries its own channel.
type Sound struct {
	Group   string `json:"group"`
	Number  int    `json:"number"`
	Name    string `json:"name"`
	Channel int    `json:"channel,omitempty"`
}

type Part struct {
	Number    int    `json:"number"`
	Channel   int    `json:"channel"`
	Patch     *Sound `json:"patch,omitempty"`
	RhythmSet *Sound `json:"rhythmSet,omitempty"`
	Level     int    `json:"level"`
	Pan       int    `json:"pan"`
	Output    string `json:"output"`
}

// Settings are the system-wide switches, channels and clock. A zero
// ControlChannel means that Performance control is off.
type Settings struct {
	DeviceID       int    `json:"deviceID"`
	Effects        bool   `json:"effects"`
	Chorus         bool   `json:"chorus"`
	Reverb         bool   `json:"reverb"`
	ControlChannel int    `json:"controlChannel,omitempty"`
	ClockSource    string `json:"clockSource"`
	Tempo          int    `json:"tempo"`
}

type soundName [nameSize]byte

func (n *soundName) update(offset int, data []byte) {
	if offset >= nameSize {
		return
	}
	// A name may arrive with the rest of the Common block. One
	// character edit alone can't supply a name that we haven't read.
	if *n == (soundName{}) && (offset != 0 || len(data) < nameSize) {
		return
	}
	copy(n[offset:], data)
}

func (n soundName) String() string {
	return strings.TrimRight(string(n[:]), " \x00")
}

const (
	performanceMode = 0
	patch           = 1
	gm              = 2
)

var (
	modes   = [...]string{"Performance", "Patch", "GM"}
	groups  = [...]string{"", "USER", "CARD", "PR-A", "PR-B", "PR-C", "GM", "PR-E"}
	outputs = [...]string{"Mix", "Effects", "Direct1", "Direct2", "Patch"}
)

// State decodes only the active mode. The instrument can answer queries
// about a Performance even while it plays a single patch.
func (c *Cache) State() State {
	s := State{DeviceID: c.deviceID}
	d := c.system
	if d[0] == gm {
		s.Mode = "GM"
		return s
	}
	if !c.loaded {
		return s
	}
	s.Mode = modes[d[0]]
	s.Roland = &Settings{
		DeviceID:    c.deviceID,
		Effects:     d[8] != 0,
		Chorus:      d[9] != 0,
		Reverb:      d[10] != 0,
		ClockSource: "Internal",
		Tempo:       nibbles(d[0x60:]),
	}
	if d[0x0c] == 1 {
		s.Roland.ClockSource = "MIDI"
	}
	if d[0x1c] < 16 {
		s.Roland.ControlChannel = int(d[0x1c]) + 1
	}
	if d[0] == patch {
		s.Selection = patchSound(d[2:6], c.name)
		s.Selection.Channel = int(d[0x1d]) + 1
		return s
	}
	s.Selection = &Sound{Group: groups[1+d[1]/32], Number: int(d[1]%32) + 1, Name: c.name.String()}
	for i, p := range c.parts {
		b := p.data
		if !p.loaded || b[0] == 0 {
			continue
		}
		part := Part{
			Number:  i + 1,
			Channel: int(b[1]) + 1,
			Level:   int(b[6]),
			Pan:     int(b[7]) - 64,
			Output:  outputs[b[10]],
		}
		sound := patchSound(b[2:6], p.name)
		if i == 9 {
			part.RhythmSet = sound
		} else {
			part.Patch = sound
		}
		s.Parts = append(s.Parts, part)
	}
	return s
}

func patchSound(data []byte, name soundName) *Sound {
	group := ""
	if data[0] == 2 {
		group = fmt.Sprintf("SR-JV80-%02d", data[1])
	} else if data[0] == 0 && int(data[1]) < len(groups) {
		group = groups[data[1]]
	}
	return &Sound{Group: group, Number: nibbles(data[2:]) + 1, Name: name.String()}
}

// The manual marks values split into two four-bit digits with #.
func nibbles(data []byte) int {
	return int(data[0])*16 + int(data[1])
}
