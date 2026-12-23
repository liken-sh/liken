package main

// contributordeaths.go learns that someone died. The ids fact reads a
// person's death date once, so a death after that read would stay unknown.
// Once a day the contributor.deaths fact asks Wikidata for everyone who died
// in the last 30 days, and finds the library's people in the answer. The
// request holds two dates and nothing about the library.
//
// Wikidata's date is never written into an entry, because anyone can edit
// it. A match opens the ids gap of that person, and TMDb's answer decides.
// The fact also lists the people whose known death is recent, so that a date
// TMDb takes back is removed.

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// The days of deaths one ask covers, which is also how long TMDb is asked
	// each day about a person it has no date for.
	deathWindowDays = 30
	// The time from one ask to the next, whatever the first one's result.
	deathAskInterval = errorRetryInterval
	// The number of ids one catalog query names.
	deathMatchBatch = 200
)

// One person of the library who may have died lately: the person's
// directory, relative to the library root, and the date Wikidata or the
// catalog gave.
type deathEntry struct {
	Contributor string `yaml:"contributor"`
	Died        string `yaml:"died"`
}

// The gap of the fact is the store itself. It opens when the library has
// people and the last ask is a day old.
func contributorDeathsGapSQL() string {
	return `SELECT '` + contributorsDirectory + `' WHERE EXISTS ` +
		`(SELECT 1 FROM contributors WHERE library = ?1) ` +
		`AND NOT EXISTS (SELECT 1 FROM attempts WHERE library = ?1 ` +
		`AND item = '` + contributorsDirectory + `' ` +
		`AND ` + attemptFactColumn + ` = '` + factContributorDeaths + `' ` +
		`AND at >= ?3 AND at >= ?4 AND ` + retriedAttemptCounts("") + `)`
}

// The people on the list whom the ids fact has not asked about since the ask
// that listed them. Every row of the list carries the time of the last ask,
// so each ask opens each person once.
func listedDeathsSQL() string {
	return `SELECT d.item FROM attempts AS d LEFT JOIN attempts AS a ` +
		`ON a.library = d.library AND a.item = d.item ` +
		`AND a.` + attemptFactColumn + ` = '` + factContributorIDs + `' ` +
		`WHERE d.library = ?1 AND d.` + attemptFactColumn + ` = '` + factContributorDeaths + `' ` +
		`AND d.item != '` + contributorsDirectory + `' AND (a.at IS NULL OR a.at < d.at)`
}

// The attempts rows of the listed people. All of them carry the time of the
// ask, because the report's oldest attempt of a fact is the oldest of its
// rows, and the schedule reads it as the time of the last ask.
func deathRows(library string, ledger likenLedger) []attemptRow {
	asked := ledger.attemptAt(likenSelfPath)
	if asked.At.IsZero() {
		return nil
	}
	rows := make([]attemptRow, 0, len(ledger.Deaths))
	for _, entry := range ledger.Deaths {
		rows = append(rows, attemptRow{Library: library, Item: entry.Contributor, Fact: factContributorDeaths,
			At: asked.At.Unix(), Result: attemptFound, Provider: providerBlockWikidata})
	}
	return rows
}

// The rows of the store's own ledger, for the walk and for this fact's own
// write.
func readContributorStore(root, library string, result *walkResult) {
	readLikenDir(likenDir{root: root, dir: filepath.Join(root, contributorsDirectory), library: library,
		item: contributorsDirectory, facts: []string{factContributorDeaths}}, result)
}

func (e *enricher) contributorDeathsFact(ctx context.Context) error {
	requests := newProviderRequests(providerBlockWikidata, wikidataAPIBase, e.providerTransport,
		func(request *http.Request) { authorizeWikidata(request, "") })
	requests.recordTo(e.tallies)
	return e.contributorDeaths(ctx, requests)
}

func (e *enricher) contributorDeaths(ctx context.Context, requests providerRequests) error {
	now := time.Now().UTC().Truncate(time.Second)
	gap, err := e.gaps(ctx, factContributorDeaths, now)
	if err != nil || len(gap) == 0 {
		return err
	}
	store := filepath.Join(e.root, contributorsDirectory)
	ledger, err := readLikenLedger(store, factContributorDeaths)
	if err != nil {
		e.logf("could not read the ledger of recent deaths, so this run asks nothing: %v", err)
		return nil
	}
	// The ledger is the clock, and the catalog's row is a copy of it. The
	// copy is behind in a catalog that is built again, and where another
	// cluster on the same volume asked.
	if !deathsAnswered(ledger, now, e.refresh.of(factContributorDeaths)) {
		if err := e.askDeaths(ctx, requests, store, ledger, now); err != nil {
			return err
		}
	}
	return e.writeDeathRows(ctx)
}

// Whether the last ask still stands, by the rule of the gap query.
func deathsAnswered(ledger likenLedger, now time.Time, reopen reopenTime) bool {
	asked := ledger.attemptAt(likenSelfPath)
	if now.Sub(asked.At) > deathAskInterval {
		return false
	}
	at := asked.At.Unix()
	return at >= refreshSeconds(reopen.refresh, now) &&
		(asked.Result == attemptFound || at >= refreshSeconds(reopen.retry, now))
}

// One ask. The ledger takes the time first, as an error, so a volume that
// takes no write costs no request, and a run that stops here asks again
// tomorrow. Until an answer replaces the list, the people of the last one
// stay on it.
func (e *enricher) askDeaths(ctx context.Context, requests providerRequests, store string,
	ledger likenLedger, now time.Time) error {
	since := deathsSince(now)
	kept := slices.DeleteFunc(slices.Clone(ledger.Deaths), func(entry deathEntry) bool { return entry.Died < since })
	if err := e.noteDeaths(store, now, attemptError, e.listable(kept)); err != nil {
		e.logf("could not record an ask for recent deaths, so this run asks nothing: %v", err)
		return nil
	}
	named, err := askRecentDeaths(ctx, requests, now)
	if err != nil {
		e.tallies.add(tallyAttempts, 1, "fact", factContributorDeaths, "result", attemptError)
		e.logf("could not ask Wikidata who died since %s: %v", since, err)
		return nil
	}
	listed, err := e.catalog.recentlyDead(ctx, e.library, since, now.Format(time.DateOnly))
	if err != nil {
		return fmt.Errorf("reading the recent deaths of %s: %w", e.library, err)
	}
	matched, err := e.catalog.contributorsNamed(ctx, e.library, named)
	if err != nil {
		return fmt.Errorf("finding the people of %s who died: %w", e.library, err)
	}
	maps.Copy(listed, matched)
	var entries []deathEntry
	for _, path := range slices.Sorted(maps.Keys(listed)) {
		entries = append(entries, deathEntry{Contributor: path, Died: listed[path]})
	}
	entries = e.listable(entries)
	result := attemptFound
	if len(entries) == 0 {
		result = attemptNothing
	}
	if err := e.noteDeaths(store, now, result, entries); err != nil {
		e.logf("could not record who died since %s: %v", since, err)
		return nil
	}
	e.tallies.add(tallyAttempts, 1, "fact", factContributorDeaths, "result", result)
	e.logf("asked Wikidata who died since %s: the list of people to read again has %d", since, len(entries))
	return nil
}

func (e *enricher) noteDeaths(store string, now time.Time, result string, entries []deathEntry) error {
	return e.writer.updateLikenLedger(store, factContributorDeaths, func(ledger *likenLedger) {
		ledger.Deaths = entries
		ledger.noteAttempt(likenAttempt{Path: likenSelfPath, At: now, Result: result,
			Provider: providerNames{providerBlockWikidata}})
	})
}

// listable leaves out the entries that the ids fact can't write: one that is
// gone, one that a merge removed, and one that a person edited. Listing an
// edited entry would open its gap, and record a fight, every day.
func (e *enricher) listable(entries []deathEntry) []deathEntry {
	return slices.DeleteFunc(entries, func(entry deathEntry) bool {
		folder := filepath.Join(e.root, entry.Contributor)
		held, data, err := readContributorFile(filepath.Join(folder, contributorFileName))
		if err != nil || data == nil || held.MergedInto != "" {
			return true
		}
		edited, err := e.contributorHeldByAnother(folder, data)
		return err != nil || edited
	})
}

// writeDeathRows makes the catalog's rows the ones the ledger holds, through
// the reader the walk uses.
func (e *enricher) writeDeathRows(ctx context.Context) error {
	result := &walkResult{}
	readContributorStore(e.root, e.library, result)
	if len(result.attempts) == 0 {
		return nil
	}
	if err := e.writeAttemptRows(ctx, result.attempts); err != nil {
		return fmt.Errorf("writing the recent deaths of %s: %w", e.library, err)
	}
	kept := map[string]bool{}
	for _, row := range result.attempts {
		kept[row.Item] = true
	}
	items, err := e.catalog.queryStrings(ctx, `SELECT item FROM attempts WHERE library = ? AND `+
		attemptFactColumn+` = '`+factContributorDeaths+`'`, []any{e.library})
	if err != nil {
		return fmt.Errorf("reading the recent deaths of %s: %w", e.library, err)
	}
	var gone []attemptKey
	for _, item := range items {
		if !kept[item] {
			gone = append(gone, attemptKey{Item: item, Fact: factContributorDeaths})
		}
	}
	_, err = e.catalog.DeleteAttempts(ctx, e.library, gone)
	return err
}

// The first day an ask covers. Dates compare as text, as the catalog holds
// them.
func deathsSince(now time.Time) string {
	return now.AddDate(0, 0, -deathWindowDays).Format(time.DateOnly)
}

// The two ids Wikidata holds that an entry can hold too: P345 is the IMDb id,
// and P4985 the TMDb person id.
//
// The hint lets the service answer the range from its index of dates, which
// is safe because every value of P570 is a date.
func deathsQuery(now time.Time) string {
	return `SELECT ?person ?died ?imdb ?tmdb WHERE { ` +
		`?person wdt:P570 ?died . hint:Prior hint:rangeSafe true . ` +
		`FILTER(?died >= "` + deathsSince(now) + `T00:00:00Z"^^xsd:dateTime ` +
		`&& ?died < "` + now.AddDate(0, 0, 1).Format(time.DateOnly) + `T00:00:00Z"^^xsd:dateTime) ` +
		`{ ?person wdt:P345 ?imdb } UNION { ?person wdt:P4985 ?tmdb } }`
}

// The death dates of one answer: the scheme, then the id.
type namedDeaths map[string]map[string]string

// note keeps the later of two dates, so a person with two is listed for as
// long as either allows.
func (n namedDeaths) note(scheme, id, died string) {
	if id != "" && died > n[scheme][id] {
		n[scheme][id] = died
	}
}

var errNobodyDied = errors.New("the answer names nobody")

func askRecentDeaths(ctx context.Context, requests providerRequests, now time.Time) (namedDeaths, error) {
	type value struct {
		Value string `json:"value"`
	}
	var answer struct {
		Results struct {
			Bindings []struct {
				Died value `json:"died"`
				IMDb value `json:"imdb"`
				TMDb value `json:"tmdb"`
			} `json:"bindings"`
		} `json:"results"`
	}
	query := url.Values{"format": {"json"}, "query": {deathsQuery(now)}}
	if err := requests.get(ctx, wikidataPath, query, &answer); err != nil {
		return nil, err
	}
	named := namedDeaths{contributorTMDbScheme: {}, contributorIMDbScheme: {}}
	for _, row := range answer.Results.Bindings {
		died, _, _ := strings.Cut(row.Died.Value, "T")
		if _, err := time.Parse(time.DateOnly, died); err != nil {
			continue
		}
		named.note(contributorIMDbScheme, row.IMDb.Value, died)
		named.note(contributorTMDbScheme, row.TMDb.Value, died)
	}
	// Somebody with one of these ids dies every day, so an answer with nobody
	// in it is a fault of the service.
	if len(named[contributorTMDbScheme])+len(named[contributorIMDbScheme]) == 0 {
		return nil, errNobodyDied
	}
	return named, nil
}

// The library's people whose known death is in the window, as the entry's
// path and the date.
func (c *Catalog) recentlyDead(ctx context.Context, library, since, today string) (map[string]string, error) {
	return c.deathsByPath(ctx, `SELECT path, died FROM contributors WHERE library = ? AND died >= ? AND died <= ?`,
		[]any{library, since, today})
}

// The library's people whom an answer names, as the entry's path and the
// answer's date.
func (c *Catalog) contributorsNamed(ctx context.Context, library string, named namedDeaths) (map[string]string, error) {
	dead := map[string]string{}
	for _, scheme := range contributorSchemes {
		for ids := range slices.Chunk(slices.Sorted(maps.Keys(named[scheme])), deathMatchBatch) {
			params := []any{library, scheme}
			for _, id := range ids {
				params = append(params, id)
			}
			paths, err := c.deathsByPath(ctx, `SELECT path, id FROM contributor_ids WHERE library = ? AND scheme = ? `+
				`AND id IN (?`+strings.Repeat(", ?", len(ids)-1)+`)`, params)
			if err != nil {
				return nil, err
			}
			for path, id := range paths {
				dead[path] = max(dead[path], named[scheme][id])
			}
		}
	}
	return dead, nil
}

// A read of two text columns, the first of them a path.
func (c *Catalog) deathsByPath(ctx context.Context, query string, params []any) (map[string]string, error) {
	held := map[string]string{}
	err := c.stream(ctx, query, params, func(cells []any) error {
		if len(cells) == 2 {
			path, _ := cells[0].(string)
			held[path], _ = cells[1].(string)
		}
		return nil
	})
	return held, err
}

// withDeath is the entry the ids fact leaves, with what TMDb's answer says of
// the person's death. An entry that gets its first death date gets the day it
// was found, which is when a screen starts to show the person. A date that
// this fact found lately, and that TMDb no longer has, is removed.
func withDeath(held, filled contributorFile, tmdb string, person tmdbPerson, now time.Time) contributorFile {
	switch {
	case held.Died == "" && filled.Died != "":
		filled.DiedFound = now.UTC().Format(time.DateOnly)
	case deathWithdrawn(held, tmdb, person, now):
		filled.Died, filled.DiedFound = "", ""
	}
	return filled
}

// The answer must be about this person, by its id. A body that parses and
// holds no person says nothing about a death.
func deathWithdrawn(held contributorFile, tmdb string, person tmdbPerson, now time.Time) bool {
	return held.DiedFound != "" && held.Died >= deathsSince(now.UTC()) &&
		strings.TrimSpace(person.Deathday) == "" && strconv.Itoa(person.ID) == tmdb
}

// Whether a source of this Library lists the fact and one lists the ids fact
// that confirms what it finds. A source that is not Ready counts, so the gap
// a person reads does not come and go with a provider's check.
func namesContributorDeaths(library *Library, providers providerSet) bool {
	return namesFact(library, providers, factContributorDeaths) && namesFact(library, providers, factContributorIDs)
}

// reportFor is the report as this Library's sources read it. The reporter
// reads no Library, so it counts the daily ask for each one. A Library that
// never asks has no such gap.
func reportFor(library *Library, report *libraryReport, providers providerSet) *libraryReport {
	if report == nil || namesContributorDeaths(library, providers) {
		return report
	}
	read := *report
	read.Gaps = maps.Clone(report.Gaps)
	delete(read.Gaps, factContributorDeaths)
	return &read
}

// When the last ask became a day old, which is the cause of a Job where no
// walk has come since, and the zero time while the ask stands. A Library that
// has never asked does so on its next walk.
func deathsAskCause(library *Library, report *libraryReport, providers providerSet, now time.Time) time.Time {
	asked, held := report.OldestAttempts[factContributorDeaths]
	if !held || !namesContributorDeaths(library, providers) {
		return time.Time{}
	}
	if due := asked.Add(deathAskInterval); !due.After(now) {
		return due
	}
	return time.Time{}
}

// Whether the fact is due by its clock. The reporter counts the gap when the
// catalog changes, so its count can be from before the day passed.
func deathsAskHasWork(library *Library, report *libraryReport, providers providerSet, fact string, now time.Time) bool {
	return fact == factContributorDeaths && !deathsAskCause(library, report, providers, now).IsZero()
}
