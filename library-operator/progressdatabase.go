package main

// progressdatabase.go is the recorder on a Database of sqlite-operator (plan
// 122). An annotation on the Catalog puts it there. The rows of the store in
// Corrosion arrive with progress-import, and until then the recorder takes no
// message. The broker keeps the retained ones, and the Jellyfin role reads all
// positions again when the recorder is online.

import (
	"context"
	"encoding/json"
	"os"
	"sync/atomic"
	"time"
)

const (
	// The directory of the Database in the pod, and its name. A recorder on the
	// store in Corrosion has neither.
	progressDatabaseVariable     = "LIBRARY_PROGRESS_DATABASE"
	progressDatabaseNameVariable = "LIBRARY_PROGRESS_DATABASE_NAME"
)

// progressStoreReport says on the bus whether the Database has the rows. The
// operator makes the condition of it, and then moves the screens.
type progressStoreReport struct {
	Database string `json:"database"`
	Imported bool   `json:"imported"`
}

type progressDatabase struct {
	name string
	open func(ctx context.Context) (storeCopy, error)
	// The newest report, for each connection to the broker.
	report atomic.Pointer[progressStoreReport]
}

const databaseRetry = 10 * time.Second

func newProgressDatabase() *progressDatabase {
	dir := os.Getenv(progressDatabaseVariable)
	if dir == "" {
		return nil
	}
	return &progressDatabase{name: os.Getenv(progressDatabaseNameVariable),
		open: func(ctx context.Context) (storeCopy, error) {
			return openStoreFile(ctx, "the progress store", dir, "")
		}}
}

// serveDatabase is serve for a recorder on a Database.
func (p *progress) serveDatabase(stopped context.Context) {
	defer p.runBus()()
	store := p.openDatabase(stopped)
	if store == nil {
		return
	}
	p.store.copy, p.totals.agent.copy = store, store
	// A Database says itself when a copy has caught up and when a row is on
	// other machines. Corrosion's answers to both are in other places.
	p.totals.verdict, p.copies = "", 1
	if !p.waitForImport(stopped) {
		return
	}
	p.subscribe()
	p.recording.Store(true)
	p.bus.Publish(p.availabilityTopic, []byte(availabilityOnline), true)
	p.record(stopped)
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
	go followTableChanges(following, p.totals.agent, "plays", changed, p.logf)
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
		report := &progressStoreReport{Database: p.database.name, Imported: row != nil}
		if last := p.database.report.Swap(report); last == nil || *last != *report {
			p.bus.Publish(progressStoreTopic(p.topicBase, p.namespace), report.payload(), true)
			if !report.Imported {
				p.logf("recording nothing until progress-import has filled the Database %s", p.database.name)
			}
		}
		if report.Imported {
			return true
		}
	}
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
