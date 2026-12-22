package worker

// Extraction asks plate-solver, which mounts the same outbox read-only,
// for the stars of a frame.

import (
	"context"
	"errors"
	"fmt"

	"github.com/liken-sh/liken/astrophotography-operator/outbox"
	platesolver "github.com/liken-sh/liken/celestial/plate-solver/client"
)

// ErrBadRequest marks a request that the worker refuses.
var ErrBadRequest = errors.New("the worker does not accept the request")

// Extractor reads and changes one outbox.
type Extractor struct {
	// Outbox is the directory where the pod mounts the outbox claim,
	// outbox.Root.
	Outbox string
	// PlateSolver finds the stars of a frame. Its directory of frames is
	// the same outbox.
	PlateSolver *platesolver.Client
}

// Extract returns the stars of one frame, and how wide they are.
//
// The runner asks only after the camera's driver reports the frame saved,
// which it does after it closes the file. On a network file system the
// file can still look short from here for a moment. plate-solver then says
// that the frame is not complete, and the operator asks again.
func (e Extractor) Extract(ctx context.Context, request ExtractRequest) (ExtractResponse, error) {
	frame, err := outbox.Parse(request.Frame)
	if err != nil {
		return ExtractResponse{}, fmt.Errorf("%w: %v", ErrBadRequest, err)
	}
	found, err := e.PlateSolver.Stars(ctx, platesolver.StarsQuestion{Frame: frame.Path()})
	if err != nil {
		return ExtractResponse{}, err
	}
	return ExtractResponse{
		Width: found.Width, Height: found.Height, Found: found.Found, Stars: found.Stars, MedianFWHM: found.MedianFWHM,
	}, nil
}
