package outbox

import "github.com/liken-sh/liken/astrophotography-operator/solver"

// The HTTP API of an outbox pod, which the operator calls and the Rust
// program in frames/ serves. The tests of both read testdata/answers.json. The
// operator runs one outbox pod for each Reservation that is Activating
// or Ready and has an outbox. The pod mounts the outbox and reports its
// contents and free space. plate-solver runs beside it with the same
// outbox, and finds the stars of a frame for it.
//
// A request that fails gets a status other than 2xx and a line of text
// that gives the reason. 503 means that plate-solver gave no answer, or
// that the frame is not complete yet, so the same request can succeed
// later.

const Port = 8080

const (
	// PathExtract accepts a POST with an ExtractRequest and returns an
	// ExtractResponse.
	PathExtract = "/extract"
	// PathOutbox accepts a GET and returns a ContentsResponse.
	PathOutbox = "/outbox"
	// PathCentering accepts a DELETE of PathCentering + <FRAMEID> and
	// deletes that centering frame from the outbox.
	PathCentering = "/centering/"
)

// ExtractRequest asks the outbox pod for the stars of one frame in the
// outbox.
type ExtractRequest struct {
	// Frame is the frame's path relative to the outbox's root
	// (Frame.Path).
	Frame string `json:"frame"`
}

// ExtractResponse has the stars of a frame. The operator sends them to the
// solver.
type ExtractResponse struct {
	// Width and Height are the size of the frame in pixels.
	Width  int `json:"width"`
	Height int `json:"height"`
	// Found is the number of stars in the frame. Stars lists only the
	// brightest of them, brightest first, up to a limit of plate-solver.
	Found int           `json:"found"`
	Stars []solver.Star `json:"stars"`
	// MedianFWHM is the median full width at half maximum of the stars, in
	// pixels. It is nil when no star has a width, which says nothing about
	// the focus.
	MedianFWHM *float64 `json:"medianFWHM,omitempty"`
}

type ContentsResponse struct {
	// FreeBytes is the free space that statfs reports to the outbox pod for
	// the outbox's file system. For a local-path claim that is the free
	// space of the node's file system that all local-path claims share,
	// not the size the claim requested.
	FreeBytes int64 `json:"freeBytes"`
	// Frames lists the frames in the targets' directories, each as a path
	// relative to the outbox's root, sorted by path. It leaves out the
	// centering frames.
	Frames []string `json:"frames"`
}
