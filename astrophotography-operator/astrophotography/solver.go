package astrophotography

// A Solver finds where a frame points. The operator runs one pod for each
// Solver, with plate-solver and a star catalog. The pod solves the star
// lists of every Target in the namespace that names the Solver.

import "github.com/liken-sh/liken/observatory-operator/observatory"

type Solver = Object[SolverSpec, SolverStatus]

type SolverSpec struct {
	Catalog Catalog `json:"catalog"`
	// Search sets how far from the expected position a solve looks. The
	// CRD supplies a default when it is omitted.
	Search Search `json:"search,omitzero"`
}

// Catalog is the star catalog that the solver matches frames against.
type Catalog struct {
	// Image is an image that has the catalog in the file catalog.bin and no
	// program. The solver's pod mounts it as a volume. The CRD has no
	// default, because the license of the data doesn't allow every use, so
	// a person chooses it. It is empty on a Solver from before the field
	// existed.
	Image string `json:"image"`
}

// Search is the order of attempts to solve one frame. The operator first
// asks for a solve within Radii[0] of the position it expects, then within
// each next radius while the frame does not solve.
type Search struct {
	// Radii are the radii of the attempts, in degrees, in order.
	Radii []float64 `json:"radii,omitempty"`
}

type SolverStatus struct {
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	// Endpoint is the solver's Service. It is set only while the pod is
	// ready.
	Endpoint *observatory.Endpoint `json:"endpoint,omitempty"`
	// Catalog is the catalog that the solver's pod has open. It is set only
	// while the pod is ready.
	Catalog    *StarCatalog `json:"catalog,omitempty"`
	Conditions []Condition  `json:"conditions,omitempty"`
}

// StarCatalog describes an open star catalog, from the header of its file.
type StarCatalog struct {
	// Release is the release of Gaia that the stars come from, such as DR4.
	// It is empty when plate-solver doesn't know the release.
	Release string `json:"release,omitempty"`
	// LimitingMagnitude is the faintest magnitude that the catalog can
	// have. A small catalog keeps only the brightest stars of each part of
	// the sky, so Stars tells two catalogs apart and this doesn't.
	LimitingMagnitude float64 `json:"limitingMagnitude"`
	Stars             int64   `json:"stars"`
}
