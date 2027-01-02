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
	"maps"
	"time"
)

// The time from one ask to the next, whatever the first one's result.
const deathAskInterval = 24 * time.Hour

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
