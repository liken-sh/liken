package astrophotography

// The condition types of Target and Solver, and the reasons each one
// reports. Each transition of a condition posts one Event.

// The conditions of a Target.
const (
	// ConditionComplete is True when every sequence has archived at
	// least its count of frames.
	ConditionComplete = "Complete"
	// ConditionImaging is True while a Reservation images the Target,
	// and its reason is the current step.
	ConditionImaging = "Imaging"
	// ConditionArchiveAvailable is True when the last promotion
	// succeeded.
	ConditionArchiveAvailable = "ArchiveAvailable"
)

// The reasons of Complete.
const (
	ReasonArchived = "Archived"
	ReasonWorkLeft = "WorkLeft"
)

// The reasons of Imaging. Slewing, Centering, Guiding, and Exposing
// are the steps while the condition is True. The others give the
// reason it is False.
const (
	ReasonSlewing         = "Slewing"
	ReasonCentering       = "Centering"
	ReasonGuiding         = "Guiding"
	ReasonExposing        = "Exposing"
	ReasonWaiting         = "Waiting"
	ReasonSuspended       = "Suspended"
	ReasonSequencesDone   = "SequencesDone"
	ReasonNoTrain         = "NoTrain"
	ReasonNoFilter        = "NoFilter"
	ReasonSlewFailed      = "SlewFailed"
	ReasonCenteringFailed = "CenteringFailed"
	ReasonGuidingFailed   = "GuidingFailed"
	ReasonOutboxFull      = "OutboxFull"
	// ReasonExposureFailed means the last exposure produced no frame.
	// When the camera failed, the runner keeps the Target and starts the
	// next exposure after a wait. When a sequence's settings do not
	// parse, the runner releases the Target and records status.failed.
	ReasonExposureFailed = "ExposureFailed"
	// ReasonDeleting means the Target is deleted but frames of it are
	// still in an outbox. No Reservation claims it, and its finalizer
	// keeps it until promotion moves those frames.
	ReasonDeleting = "Deleting"
	// ReasonBelowHorizon means the Target is below the telescope's
	// horizon. No runner claims it, and the runner that had claimed it
	// releases it before the next frame.
	ReasonBelowHorizon = "BelowHorizon"
	// ReasonSkyNoAnswer means that sky, the sidecar that computes where a
	// Target is, gives no answer. No runner claims the Target or slews to
	// it until sky answers.
	ReasonSkyNoAnswer = "SkyNoAnswer"
	// ReasonOutboxNotReady means that the reservation's outbox pod, which each
	// frame needs, does not answer yet. The runner keeps the Target and
	// slews to it when the outbox pod answers.
	ReasonOutboxNotReady = "OutboxNotReady"
)

// The reasons of ArchiveAvailable.
const (
	ReasonPromoted      = "Promoted"
	ReasonClaimMissing  = "ClaimMissing"
	ReasonUnschedulable = "Unschedulable"
	ReasonCopyFailed    = "CopyFailed"
	ReasonVerifyFailed  = "VerifyFailed"
	ReasonNameConflict  = "NameConflict"
)

// The condition of a Solver and its reasons.
const (
	ConditionReady = "Ready"
	ReasonLoaded   = "Loaded"
	// ReasonNoCatalog means that the Solver has no spec.catalog. The CRD
	// refuses a new Solver without one, but a Solver from before the field
	// existed stays in the cluster until a person edits it.
	ReasonNoCatalog = "NoCatalog"
	// ReasonCatalogPullFailed means that the node can't pull the image of
	// the catalog.
	ReasonCatalogPullFailed = "CatalogPullFailed"
	// ReasonCatalogNotMounted means that the API server or the container
	// runtime doesn't mount an image as a volume.
	ReasonCatalogNotMounted = "CatalogNotMounted"
	// ReasonCatalogNotOpened means that plate-solver can't read the file of
	// the catalog, or that the file isn't there.
	ReasonCatalogNotOpened = "CatalogNotOpened"
	ReasonPodNotReady      = "PodNotReady"
)
