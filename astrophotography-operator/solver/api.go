// Package solver is the binary's solver mode. It runs in the pod of a
// Solver, beside plate-solver, which has the star catalog. The mode serves
// HTTP to the operator, and asks plate-solver each question over a Unix
// socket. This file defines the HTTP API that the operator calls.
//
// A request that fails gets a status other than 2xx and a line of text
// that gives the reason. 503 means that plate-solver gave no answer, so
// the same request can succeed later. A frame that matches no stars is not
// a failure: the response is a SolveResponse with Solved false.
package solver

import (
	"time"

	"github.com/liken-sh/liken/astrophotography-operator/astrophotography"
	"github.com/liken-sh/liken/astrophotography-operator/coordinates"
	platesolver "github.com/liken-sh/liken/celestial/plate-solver/client"
)

// Port is the port that the solver listens on and its Service exposes.
const Port = 8080

const (
	// PathSolve takes a POST with a SolveRequest and responds with a
	// SolveResponse. plate-solver answers one question at a time, so a
	// second request waits for the first to finish.
	PathSolve = "/solve"
	// PathCatalog takes a GET and responds with a Catalog. The catalog of
	// a pod never changes, because it is an image. It is also the pod's
	// readiness probe, so a ready pod has its catalog open.
	PathCatalog = "/catalog"
)

// SolveRequest is the star list of one frame, and where the operator
// expects the frame to point.
type SolveRequest struct {
	// Width and Height are the size of the frame in pixels.
	Width  int                `json:"width"`
	Height int                `json:"height"`
	Stars  []platesolver.Star `json:"stars"`
	// Center is the expected center, J2000, in degrees, and Radius is how
	// far from it the frame can point, in degrees.
	Center coordinates.Position `json:"center"`
	Radius float64              `json:"radius"`
	// ScaleLow and ScaleHigh bound the plate scale, in arcseconds per
	// pixel.
	ScaleLow  float64 `json:"scaleLow"`
	ScaleHigh float64 `json:"scaleHigh"`
	// Time is when the frame was exposed. The stars move a little from
	// year to year, and the solver puts each one where it was then.
	Time time.Time `json:"time"`
}

// SolveResponse says where a frame points, or why its stars match nothing.
type SolveResponse struct {
	Solved bool `json:"solved"`
	// Reason and LimitReached are for a frame that is not solved.
	// LimitReached means that the time for the search ran out before it
	// covered the radius, so the frame can still point there.
	Reason       string `json:"reason,omitempty"`
	LimitReached bool   `json:"limitReached,omitempty"`
	// Center is the center of the frame in degrees, J2000. This field and
	// the ones after it are set only when Solved is true.
	Center *coordinates.Position `json:"center,omitempty"`
	// Scale is the plate scale in arcseconds per pixel. Rotation is the
	// direction of the frame's y axis on the sky in degrees: 0 is north,
	// and 90 is east.
	Scale    float64 `json:"scale,omitempty"`
	Rotation float64 `json:"rotation,omitempty"`
	// Parity is positive for a frame that shows the sky as the eye does,
	// and negative for a mirror image.
	Parity platesolver.Parity `json:"parity,omitempty"`
	// Matched is how many of the stars are on a star of the catalog.
	Matched int `json:"matched,omitempty"`
}

// Catalog is the star catalog that the solver has open.
type Catalog = astrophotography.StarCatalog
