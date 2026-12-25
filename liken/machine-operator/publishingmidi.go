package main

// Publishing for MIDI: the ports of a card, and the kernel's MIDI
// router.
//
// To the kernel, a MIDI port belongs to a sound card, so a USB keyboard
// is a card with a control node and a raw MIDI node, and an audio
// interface with MIDI jacks has raw MIDI nodes beside its PCM nodes. A
// sound server needs none of the MIDI nodes, and a program that carries
// notes needs none of the PCM nodes. So publishAudio publishes the MIDI
// of a card as a device of its own.
//
// The router is the ALSA sequencer, which snd_seq registers. It belongs
// to no card, and it is one service of the whole kernel, so the bus walk
// does not find it, as it does not find /dev/kvm
// (publishingvirtualization.go). A program that opens the router can
// read and connect the MIDI ports of every other program and card on the
// machine. So the device is exclusive.
//
// The router needs no other node. A program sets the tempo and the timer
// of a sequencer queue with ioctls on /dev/snd/seq, and the kernel opens
// the timer itself (sound/core/seq/seq_timer.c). /dev/snd/timer is for a
// program that uses an ALSA timer directly, and no device has it.

import (
	"slices"
	"strings"

	"github.com/liken-sh/liken/liken/hardware"
	"github.com/liken-sh/liken/liken/kubernetes"
)

const midiSuffix = "-midi"

// supportsMIDIAttribute marks a device with MIDI ports. Like
// supportsSoundAttribute, its domain belongs to no single driver.
const supportsMIDIAttribute = "midi.liken.sh/supportsMidi"

// midiRouterAttribute marks the device that has the MIDI router.
const midiRouterAttribute = "midi.liken.sh/router"

// midiNodeNames are the names of a MIDI port's nodes, before the
// numbers. midiC is a raw MIDI port, and umpC is a MIDI 2.0 endpoint.
// The others are the OSS names for the first two ports of a card, which
// the kernel registers under the card when it is built with
// CONFIG_SND_OSSEMUL (sound/core/rawmidi.c, sound/sound_core.c). They
// open the same ports.
var midiNodeNames = []string{"midiC", "umpC", "midi", "dmmidi", "amidi", "admmidi"}

func isMIDINode(path string) bool {
	return slices.Contains(midiNodeNames, soundNodeName(path))
}

// soundNodeName returns the name of a sound node before its numbers:
// midiC for /dev/snd/midiC1D0.
func soundNodeName(path string) string {
	name := path[strings.LastIndex(path, "/")+1:]
	if i := strings.IndexAny(name, "0123456789"); i >= 0 {
		return name[:i]
	}
	return name
}

const (
	midiRouterName   = "sound-seq"
	midiRouterNode   = "/dev/snd/seq"
	midiRouterModule = "snd_seq"
)

// midiRouterDevices returns the router's device, or nothing while
// snd_seq is not loaded.
func midiRouterDevices(sysRoot string) ([]kubernetes.SliceDevice, error) {
	node, err := hardware.ReadClassNode(sysRoot, "sound", "seq")
	if err != nil || node != midiRouterNode {
		return nil, err
	}
	attrs := map[string]kubernetes.DeviceAttribute{
		"class":             kubernetes.AttrString("sequencer"),
		"subsystem":         kubernetes.AttrString("sound"),
		midiRouterAttribute: kubernetes.AttrBool(true),
	}
	if err := addModuleDriver(sysRoot, midiRouterModule, attrs); err != nil {
		return nil, err
	}
	return []kubernetes.SliceDevice{{Name: midiRouterName, Attributes: attrs}}, nil
}
