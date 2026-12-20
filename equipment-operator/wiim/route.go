package wiim

import "github.com/liken-sh/liken/equipment-operator/equipment"

// Capabilities lists the names the driver can send. Which physical
// inputs are present depends on the amp.
func (c *Client) Capabilities() equipment.Capabilities {
	return equipment.Capabilities{
		Standby:    c.HasStandby(),
		Volume:     equipment.VolumeRange{Max: volumeStepMax, Step: 1},
		Inputs:     inputNames(),
		SoundModes: []string{},
	}
}

// The protocol has only one power state. After a missed identity check
// the last report stays visible, but a command must wait for the amp to
// identify itself again.
func (c *Client) MainRouteRead(_ bool, input, soundMode bool) bool {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return c.reachable == equipment.ConditionTrue && c.misses == 0 &&
		(!input || c.playbackRead.input) && !soundMode
}

func (c *Client) ValidateRoute(input, soundMode string) string {
	if _, ok := modeForInput(input); input != "" && !ok {
		return "InvalidInput"
	}
	if soundMode != "" {
		return "UnsupportedSoundMode"
	}
	return ""
}
