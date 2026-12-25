package main

// jobcopy.go is how the containers of a Job know that they all work in one
// copy of a Database. sqlite-operator can put another copy in the place of a
// damaged one while a pod runs. The rows that the Job wrote before can be gone
// then, and no answer about later writes names them.

import (
	"context"
	"fmt"
)

// copyNoteTable is in the file for the marks of a walk, which the containers
// of one Job share. It has one row.
const copyNoteTable = "copy_of_the_job"

// noteCopy keeps the copy that caught up as the one of the Job, and fails in a
// container whose Job began in another one. A container that shares no file
// with others knows only its own copy.
func (c *Catalog) noteCopy(ctx context.Context, caughtUp cursor) error {
	c.site = caughtUp.site
	if c.marks == nil {
		return nil
	}
	if _, err := c.marks.apply(ctx, []statement{
		{sql: `CREATE TABLE IF NOT EXISTS ` + copyNoteTable + ` (one INTEGER PRIMARY KEY, site INTEGER NOT NULL) STRICT`},
		{sql: `INSERT INTO ` + copyNoteTable + ` (one, site) VALUES (1, ?) ON CONFLICT (one) DO NOTHING`,
			params: []any{caughtUp.site}},
	}); err != nil {
		return err
	}
	if _, err := c.copy.query(ctx, statement{sql: `SELECT site FROM ` + copyNoteTable}, nil, func(cells []any) error {
		c.site = cells[0].(int64)
		return nil
	}); err != nil {
		return err
	}
	return c.sameCopy(caughtUp.site)
}

// sameCopy is an errWriteAgain when the site is not that of the copy in which
// the Job began. The Job then fails, and Kubernetes starts it again.
func (c *Catalog) sameCopy(site int64) error {
	if c.site == 0 || c.site == site {
		return nil
	}
	return fmt.Errorf("the Job began in the copy %d and is in the copy %d now: %w", c.site, site, &writeAgainError{})
}

// stillSameCopy is sameCopy for the copy as it is now.
func (c *Catalog) stillSameCopy(ctx context.Context) error {
	if c.site == 0 {
		return nil
	}
	now, err := c.copy.query(ctx, statement{sql: `SELECT 1`}, nil, func([]any) error { return nil })
	if err != nil {
		return err
	}
	return c.sameCopy(now.site)
}
