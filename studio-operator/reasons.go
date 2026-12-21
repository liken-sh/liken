package main

import "github.com/liken-sh/liken/studio-operator/studio"

// The condition types and their reasons. A condition's reason is also
// the reason of the Event that its transition posts. People match both
// in kubectl and in scripts, so a changed name is a changed API. The
// reasons of WiringValid=False are in the studio package, which
// recording-operator reads too.

const (
	conditionReady       = studio.ConditionReady
	conditionWiringValid = "WiringValid"
	conditionReachable   = "Reachable"
)

// The reason of WiringValid=True.
const reasonNamesResolved = "NamesResolved"

// The reasons of a Ready condition that come from the selection of a
// Source. A Studio and a Mixer share them.
const (
	reasonSourceKindMissing   = "SourceKindMissing"
	reasonDeviceClassNotFound = "DeviceClassNotFound"
	reasonSelectorError       = "SelectorError"
	reasonPoolIncomplete      = "PoolIncomplete"
	reasonNoMatch             = "NoMatch"
	reasonSeveralMatches      = "SeveralMatches"
	reasonNotASource          = "NotASource"
	reasonSourceNotFound      = "SourceNotFound"
	reasonSourceNotReady      = "SourceNotReady"
)

// The other reasons of a Studio's Ready condition.
const (
	reasonSourcesReady          = "SourcesReady"
	reasonWiringInvalid         = "WiringInvalid"
	reasonMixerNotFound         = "MixerNotFound"
	reasonSourceRepeated        = "SourceRepeated"
	reasonSourcesOnSeveralNodes = "SourcesOnSeveralNodes"
)

// The other reasons of a Mixer's Ready condition.
const (
	reasonSourceSelected   = "SourceSelected"
	reasonModelUnknown     = "ModelUnknown"
	reasonModelUnsupported = "ModelUnsupported"
	reasonSettingsUnread   = "SettingsUnread"
)

// The reasons of a Mixer's Reachable condition.
const (
	reasonAnswers     = "Answers"
	reasonConnecting  = "Connecting"
	reasonUnreachable = "Unreachable"
	reasonNoDriver    = "NoDriver"
)

// The reason of both conditions of a Mixer whose address belongs to an
// older Mixer.
const reasonAddressInUse = "AddressInUse"
