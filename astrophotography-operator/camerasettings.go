package main

// A camera's driver keeps each setting until a client changes it, so a
// setting that the runner leaves out has the value of the frame before
// it, which can be another target's. The runner therefore writes the
// binning, gain, and offset before every frame, also when the sequence
// omits them.

import (
	"github.com/liken-sh/liken/observatory-operator/observatory"
)

// cameraSetting is one number property of the camera's INDI driver, and
// the value to write to each member.
type cameraSetting struct {
	property string
	values   map[string]float64
}

// cameraSettings returns the binning, gain, and offset to write for a
// frame. When the sequence omits the binning, it is 1. When the sequence
// omits the gain or the offset, it is the one in the Camera's spec, as
// the spec is now. When the spec omits it too, the runner knows no value
// to write, and the camera keeps the one it has.
//
// A value that the sequence sets is written even when the driver does
// not define the property, so that the frame fails with a message about
// the property. A camera that lacks the property can still take the
// frames of a sequence that omits it.
func (w *work) cameraSettings(s sequenceSettings) ([]cameraSetting, error) {
	camera, err := device[observatory.Camera](w.r.o, observatory.CameraKind, w.r.namespace, w.camera.name)
	if err != nil {
		return nil, err
	}
	unbinned := 1.0
	var settings []cameraSetting
	for _, c := range []struct {
		property string
		members  []string
		sequence *int32
		omitted  *float64
	}{
		{"CCD_BINNING", []string{"HOR_BIN", "VER_BIN"}, s.binning, &unbinned},
		{"CCD_GAIN", []string{"GAIN"}, s.gain, camera.Spec.Gain},
		{"CCD_OFFSET", []string{"OFFSET"}, s.offset, camera.Spec.Offset},
	} {
		value := c.omitted
		if c.sequence != nil {
			set := float64(*c.sequence)
			value = &set
		} else if _, defined := w.r.client.Property(w.cameraDevice, c.property); !defined {
			continue
		}
		if value == nil {
			continue
		}
		values := map[string]float64{}
		for _, member := range c.members {
			values[member] = *value
		}
		settings = append(settings, cameraSetting{property: c.property, values: values})
	}
	return settings, nil
}
