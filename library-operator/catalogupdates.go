package main

// The changes of one table, followed for as long as a role runs. A change
// says that a row of the table changed, and nothing more. That is
// enough for the reporter, which reads the table's counts again on
// any change, and for a phase of a library Job, which reads its gap
// again. Neither needs values from the stream.

import (
	"context"
	"time"
)

// followUpdates follows one table until the stream ends. onOpen is called
// once it follows, and onChange for every change after that. It gives no
// cursor, because its callers read the whole table again on a change.
func (c *Catalog) followUpdates(ctx context.Context, table string, onOpen func(), onChange func()) error {
	return c.copy.follow(ctx, table, cursor{}, onOpen, onChange)
}

// Follows one table's update stream and marks a change on every
// event, opening the stream again after a backoff for as long as the
// context runs. The stream's events name no library, so the mark says
// only that something moved.
func followTableChanges(ctx context.Context, catalog *Catalog, table string, changed chan<- struct{},
	logf func(format string, args ...any)) {
	backoff := reportMinBackoff
	for ctx.Err() == nil {
		opened := false
		err := catalog.followUpdates(ctx, table,
			func() { opened = true },
			func() { markChanged(changed) })
		if err != nil && ctx.Err() == nil {
			logf("the update stream of %s ended: %v", table, err)
		}
		// The events between one stream and the next are gone, so
		// a stream that ended marks a change and the reader reads what
		// the catalog holds now.
		markChanged(changed)
		if opened {
			backoff = reportMinBackoff
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if !opened {
			backoff = min(backoff*2, reportMaxBackoff)
		}
	}
}
