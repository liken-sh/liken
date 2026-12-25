package main

// pacedcopy.go keeps a walk from holding up everyone else who writes a
// Database.
//
// The first walk of a library writes hundreds of thousands of rows, one
// transaction right after the other. The agent then sends the edits of every
// program later and later, because each has to wait behind the rows of the walk.
// In an import of 200,000 rows on three machines of 1 GB, one edit in a hundred
// of another program took 8 to 12 seconds until it was safe. With a pause after
// every 5,000 rows it took about 2 seconds, and the rows of the import were
// all safe at most a fifth later.

import (
	"context"
	"time"
)

// How many edits a walk makes before it waits until they are safe, and how long
// it waits. Without enough other machines no edit gets safe, and the walk then
// goes on without pauses.
const (
	pacedEdits = 5000
	pacedWait  = 10 * time.Second
)

// pacedCopy is a storeCopy for the one goroutine that walks.
type pacedCopy struct {
	storeCopy
	since   writeMade
	unpaced bool
}

func (p *pacedCopy) apply(ctx context.Context, statements []statement) (writeMade, error) {
	made, err := p.storeCopy.apply(ctx, statements)
	if err != nil || p.unpaced {
		return made, err
	}
	p.since = p.since.and(made)
	if p.since.version-p.since.after < pacedEdits {
		return made, nil
	}
	waiting, cancel := context.WithTimeout(ctx, pacedWait)
	defer cancel()
	// The hand-off at the end of the Job asks for all rows once more, so an
	// answer about lost ones is not needed here.
	_ = p.waitDurable(waiting, p.since, func(storeRow) bool { return false })
	p.unpaced = waiting.Err() != nil
	p.since = writeMade{}
	return made, nil
}
