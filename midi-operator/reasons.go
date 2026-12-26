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
