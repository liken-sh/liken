package main

// imdbratinggap.go is the gap of the rating.imdb fact, which differs from
// every other nfo gap in two ways. The imdb block rates episodes, and no other
// block does, so the gap holds episodes only where imdb answers the fact. And
// IMDb replaces title.ratings every day, so a rating the datasets wrote is a
// gap again after 30 days when a newer file exists. A rating another tool
// wrote into the .nfo file has no attempt, and the container reads it once.

import (
	"time"
)

// The variable that carries the Last-Modified time of title.ratings into the
// containers, from the provider's status.imdb.datasets. The operator writes it
// only where an imdb provider answers the rating for the Library, so its
// presence says the gap holds episodes and opens old ratings. An empty value
// is a provider with no time in its status yet, and the gap then opens a
// rating on the 30 days alone.
const imdbRatingsModifiedVariable = "IMDB_RATINGS_MODIFIED"

func imdbRatingEnv(library *Library, providers providerSet) []EnvVar {
	provider := imdbRatingAnswerer(library, providers)
	if provider == nil {
		return nil
	}
	value := ""
	if ratings, held := provider.Status.IMDb.dataset(datasetTitleRatings); held && !ratings.LastModified.IsZero() {
		value = ratings.LastModified.UTC().Format(time.RFC3339)
	}
	return []EnvVar{{Name: imdbRatingsModifiedVariable, Value: value}}
}

// The gap count the operator schedules on. The reporter reads no Library, so
// it counts the episodes of every Library, and a Library whose rating
// another block answers has no container that asks for them.
func scheduledGap(library *Library, report *libraryReport, providers providerSet, fact string) int {
	count := report.Gaps[fact]
	if fact == factRatingIMDb && imdbRatingAnswerer(library, providers) == nil {
		count -= report.EpisodeGaps[fact]
	}
	return count
}

// How long a rating that the datasets wrote stands before it is read again. The
// gap of every dated fact in programs/ has the same time.
const defaultRetryInterval = 30 * 24 * time.Hour

// When a rating the datasets wrote became old enough to read again: 30 days
// after the oldest rating.imdb attempt, where an imdb provider answers the
// rating for this Library, and the zero time otherwise. The reporter counts
// the gap with no dataset time, so an old rating counts as filled, and the
// oldest attempt says whether one is past the 30 days, the way
// refreshHasWork reads a refresh. While the provider is Stale, IMDb has
// published no newer file, so a run would read the same file again for
// nothing, and the time is zero.
func datasetReopenCause(library *Library, report *libraryReport, providers providerSet,
	now time.Time) time.Time {
	provider := imdbRatingAnswerer(library, providers)
	if provider == nil || provider.stale() {
		return time.Time{}
	}
	oldest, held := report.OldestAttempts[factRatingIMDb]
	if !held {
		return time.Time{}
	}
	if reopened := oldest.Add(defaultRetryInterval); !reopened.After(now) {
		return reopened
	}
	return time.Time{}
}

// Whether the fact is rating.imdb and one of its ratings is old enough to
// read again.
func datasetRefreshHasWork(library *Library, report *libraryReport, providers providerSet,
	fact string, now time.Time) bool {
	return fact == factRatingIMDb && !datasetReopenCause(library, report, providers, now).IsZero()
}
