package behringer

import (
	"fmt"

	"github.com/liken-sh/liken/studio-operator/mixer"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// compose returns the settings that the session has read. A value that
// is unknown is left out and named in the problems.
func (s *session) compose() *mixer.Reading {
	routing, faders := s.routing()
	reading := &mixer.Reading{
		Model: s.identity.model, Firmware: s.identity.firmware, Supported: true,
		Inputs: s.inputs(faders), Behringer: &studio.BehringerStatus{USB: routing, Aux: s.aux()},
	}
	for _, q := range s.wanted {
		_, known := s.values[q]
		switch {
		case s.faults[q] != nil:
			reading.Problems = append(reading.Problems, fmt.Sprintf("%s %v", q, s.faults[q]))
		case !known:
			reading.Problems = append(reading.Problems, fmt.Sprintf("%s wasn't answered", q))
		}
	}
	return reading
}

// routing returns the USB channels, and the inputs whose fader changes
// what a USB channel carries.
func (s *session) routing() (channels []studio.USBChannel, faders map[int]bool) {
	faders = map[int]bool{}
	for channel := 1; channel <= s.model.usbChannels; channel++ {
		signal, hasSignal := s.values[usbSignal(channel)]
		tap, hasTap := s.values[usbTap(channel)]
		if !hasSignal && !hasTap {
			continue
		}
		usb := studio.USBChannel{Channel: channel, Signal: signal.text, Tap: tap.text}
		if hasSignal && signal.index < inputSignals {
			usb.Input = signal.index + 1
		}
		if (studio.Capture{Tap: usb.Tap}).FollowsFader() {
			faders[usb.Input] = true
		}
		channels = append(channels, usb)
	}
	return channels, faders
}

func (s *session) inputs(faders map[int]bool) []studio.MixerInput {
	var inputs []studio.MixerInput
	for number := 1; number <= s.model.inputs; number++ {
		name, known := s.values[inputName(number)]
		if !known {
			continue
		}
		input := studio.MixerInput{Number: number, Name: name.text, Preamp: s.preamp(number)}
		if on := s.isOn(inputOn(number)); on != nil {
			muted := !*on
			input.Muted = &muted
		}
		if on := s.isOn(inputFromUSB(number)); on != nil && *on {
			if channel, known := s.values[inputReturn(number)]; known {
				input.FromUSB = channel.index + 1
			}
		}
		if faders[number] {
			input.FaderDecibels = s.values[fader(number)].text
		}
		inputs = append(inputs, input)
	}
	return inputs
}

// aux returns the aux input, and nil when the mixer hasn't reported its
// name or its mute.
func (s *session) aux() *studio.AuxInput {
	name, named := s.values[auxName]
	on := s.isOn(auxOn)
	if !named && on == nil {
		return nil
	}
	aux := &studio.AuxInput{Name: name.text}
	if on != nil {
		muted := !*on
		aux.Muted = &muted
	}
	return aux
}

// preamp returns the preamp that feeds an input. It is nil when the
// input takes a line input or nothing, and until the mixer has answered
// which one it takes.
func (s *session) preamp(input int) *studio.Preamp {
	jack, known := s.values[inputJack(input)]
	if !known || jack.index >= s.model.inputs {
		return nil
	}
	number := jack.index + 1
	return &studio.Preamp{
		Number: number, GainDecibels: s.values[preampGain(number)].text, PhantomPower: s.isOn(preampPhantom(number)),
	}
}

// isOn returns the position of a switch, and nil when it is unknown.
func (s *session) isOn(q query) *bool {
	position, known := s.values[q]
	if !known {
		return nil
	}
	on := position.index == 1
	return &on
}
