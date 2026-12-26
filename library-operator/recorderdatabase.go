package main

// recorderdatabase.go is how the recorder gets its store. It takes no message
// before it has the store. The broker keeps the retained ones, and the Jellyfin
// role reads all positions again when the recorder is online.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync/atomic"
	"time"
)

const (
	// The directory of the Database in the pod, and its name.
	progressDatabaseVariable     = "LIBRARY_PROGRESS_DATABASE"
	progressDatabaseNameVariable = "LIBRARY_PROGRESS_DATABASE_NAME"
	// "true" while the claim of an earlier release's store is there. The
	// recorder then records nothing until the Database has a play, because the
	// watch history can be in that claim still.
	progressWaitsVariable = "LIBRARY_PROGRESS_WAITS_FOR_IMPORT"
)

// progressStoreReport says on the bus that the recorder has the Database open,
// and whether it waits for the watch history. The operator makes the Catalog's
// Ready condition of it.
type progressStoreReport struct {
	Database       string `json:"database"`
	WaitsForImport bool   `json:"waitsForImport"`
}

type progressDatabase struct {
	name           string
	waitsForImport bool
	open           func(ctx context.Context) (storeCopy, error)
	// The newest report, for each connection to the broker.
	report atomic.Pointer[progressStoreReport]
}

const databaseRetry = 10 * time.Second

func newProgressDatabase() (*progressDatabase, error) {
	dir := os.Getenv(progressDatabaseVariable)
	if dir == "" {
		return nil, fmt.Errorf("%s is unset, and it must name the directory of the progress store's Database", progressDatabaseVariable)
	}
	return &progressDatabase{name: os.Getenv(progressDatabaseNameVariable),
		waitsForImport: os.Getenv(progressWaitsVariable) == "true",
		open: func(ctx context.Context) (storeCopy, error) {
			return openStoreFile(ctx, "the progress store", dir, "")
		}}, nil
}

// openDatabase tries until the copy is open and has caught up. A nil is the end
// of the context.
func (p *progress) openDatabase(ctx context.Context) storeCopy {
	var store storeCopy
	for ctx.Err() == nil {
		var err error
		if store == nil {
			var opened storeCopy
			if opened, err = p.database.open(ctx); err == nil {
				store = opened
			}
		}
		if err == nil {
			if _, err = store.catchUp(ctx); err == nil {
				return store
			}
		}
		if ctx.Err() == nil {
			p.logf("waiting for the Database %s: %v", p.database.name, err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(databaseRetry):
		}
	}
	return nil
}

// waitForImport returns true once the Database has a play. The import writes all
// rows in one transaction, so the Database then has every row.
func (p *progress) waitForImport(stopped context.Context) bool {
	following, end := context.WithCancel(stopped)
	defer end()
	changed := make(chan struct{}, 1)
	markChanged(changed)
	go followTableChanges(following, p.totals.store, "plays", changed, p.logf)
	for {
		select {
		case <-stopped.Done():
			return false
		case <-changed:
		}
		row, err := p.store.row(stopped, `SELECT 1 FROM plays LIMIT 1`, nil)
		if err != nil {
			p.logf("could not read the Database %s: %v", p.database.name, err)
			time.AfterFunc(databaseRetry, func() { markChanged(changed) })
			continue
		}
		if row != nil {
			return true
		}
		if p.reportStore(true) {
			p.logf("recording nothing until the Database %s has the watch history", p.database.name)
		}
	}
}

// reportStore says whether it published something new.
func (p *progress) reportStore(waits bool) bool {
	report := &progressStoreReport{Database: p.database.name, WaitsForImport: waits}
	if last := p.database.report.Swap(report); last != nil && *last == *report {
		return false
	}
	p.bus.Publish(progressStoreTopic(p.topicBase, p.namespace), report.payload(), true)
	return true
}

func (r *progressStoreReport) payload() []byte {
	payload, _ := json.Marshal(r)
	return payload
}

// republish is for a broker that lost its retained messages.
func (d *progressDatabase) republish(bus *Bus, topic string) {
	if report := d.report.Load(); report != nil {
		bus.Publish(topic, report.payload(), true)
	}
}
