package main

// The conditions of MidiConnection and Synthesizer. A reason is
// also the reason of the Event that the transition posts. People match
// both in kubectl and in scripts, so a changed name is a changed API.

const conditionConnected = "Connected"

const (
	reasonPortsConnected = "PortsConnected"

	reasonInvalidSelector   = "InvalidSelector"
	reasonSeveralMatches    = "SeveralMatches"
	reasonNoMatch           = "NoMatch"
	reasonDifferentMachines = "DifferentMachines"
	reasonNodeNotReady      = "NodeNotReady"
	reasonConnectFailed     = "ConnectFailed"

	// reasonConnecting is between the match and the first report of the
	// pod on the machine. It stays when no pod runs there.
	reasonConnecting = "Connecting"
)

// conditionReady is of MidiClock and Sequencer.
const conditionReady = "Ready"

// conditionHearing is of a Sequencer with spec.hears. Its reasons are those of
// a selector, ConnectFailed, and PortsFound. It's apart from Ready, because a
// program plays without what it hears.
const conditionHearing = "Hearing"

const (
	// The machine of a MidiClock.
	reasonClockPublished  = "ClockPublished"
	reasonNodeNotFound    = "NodeNotFound"
	reasonNoRouter        = "NoRouter"
	reasonSeveralMachines = "SeveralMachines"

	// What a Sequencer names.
	reasonClockNotFound       = "ClockNotFound"
	reasonClockNotReady       = "ClockNotReady"
	reasonSynthesizerNotFound = "SynthesizerNotFound"

	// The program's pod. A program that starts is no fault, so its Event
	// is a Normal one.
	reasonStarting            = "Starting"
	reasonNameTaken           = "NameTaken"
	reasonPodRefused          = "PodRefused"
	reasonImagePullFailed     = "ImagePullFailed"
	reasonContainerRestarting = "ContainerRestarting"
	reasonNoFreeCable         = "NoFreeCable"

	// The program runs, and nobody hears what the spec asks for.
	reasonChannelNotReceived = "ChannelNotReceived"
	reasonPatternsRefused    = "PatternsRefused"
	reasonPatternNotFound    = "PatternNotFound"
	reasonFormNotFound       = "FormNotFound"
	reasonMeterNotPlayed     = "MeterNotPlayed"
	reasonNothingToPlay      = "NothingToPlay"

	reasonCablesConnected = "CablesConnected"
)

// reasonForeignReader is only of an Event, on a MidiClock or a Sequencer.
const reasonForeignReader = "ForeignReader"

// These are reasons of a MidiConnection from the port of a program. Each
// one ends without anybody's help, so its Event is a Normal one.
const (
	reasonClockNotSent        = "ClockNotSent"
	reasonSequencerNotRunning = "SequencerNotRunning"
	reasonMuted               = "Muted"
)

const (
	conditionPortsFound = "PortsFound"
	conditionReachable  = "Reachable"

	reasonPortsFound       = "PortsFound"
	reasonNoAnswer         = "NoAnswer"
	reasonDataRefused      = "DataRefused"
	reasonUnsupportedModel = "UnsupportedModel"
	reasonNoReturnPort     = "NoReturnPort"
	reasonAnswered         = "Answered"

	// A selection posts an Event even when the instrument stays reachable.
	reasonSelected = "Selected"
)
