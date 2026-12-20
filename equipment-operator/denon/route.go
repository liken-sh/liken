package denon

import (
	"strings"

	"github.com/liken-sh/liken/equipment-operator/equipment"
)

// Capabilities leaves the input and mode lists unknown. The receiver
// reports only the current source and decoder.
func (d *Client) Capabilities() equipment.Capabilities {
	resolution := float64(d.VolumeResolution())
	return equipment.Capabilities{
		Standby: d.HasStandby(),
		Volume:  equipment.VolumeRange{Max: denonScaleTop / resolution, Step: 1 / resolution},
	}
}

type routeRead struct {
	power, input, soundMode bool
}

func (d *Client) MainRouteRead(power, input, soundMode bool) bool {
	d.mutex.Lock()
	defer d.mutex.Unlock()
	return d.out != nil && (!power || d.routeRead.power) &&
		(!input || d.routeRead.input) && (!soundMode || d.routeRead.soundMode)
}

func (d *Client) ValidateRoute(input, soundMode string) string {
	if !routeWord(input) {
		return "InvalidInput"
	}
	// MSQUICK recalls or stores a preset, which can change the input
	// and volume along with the sound mode.
	if !routeWord(soundMode) || strings.HasPrefix(strings.ToUpper(soundMode), "QUICK") {
		return "InvalidSoundMode"
	}
	return ""
}

// SI and MS take a literal ASCII argument. A carriage return would
// start a second command and a question mark would turn a set into a
// query. Empty means the client left the field out.
func routeWord(word string) bool {
	if len(word) > 63 || strings.TrimSpace(word) != word {
		return false
	}
	for _, r := range word {
		if r < ' ' || r > '~' || r == '?' {
			return false
		}
	}
	return true
}
