package main

// enrich.go is the seam between the phase containers of a library Job and
// the operator that creates the Job. Plan 29 builds both sides on the names
// here: the roles the binary runs, the facts those roles fill, the
// results an attempt can record, and the queries that say how much work
// each fact has left. The reporter counts a gap with the same query a
// container works from, so the count the operator schedules on and the
// rows the container finds are one set.

import (
	"encoding/json"
	"slices"
	"time"
)

// The role every phase container of a library Job runs but the scan and the
// close container. It runs the facts its container names, in order, in one
// process.
const factsMode = "facts"

// The variable a facts container reads its work from: the facts it runs, by
// name, separated by commas, in the order it runs them. The container's own
// name is the phase, so kubectl get pod reads as the sequence.
const libraryFactsVariable = "LIBRARY_FACTS"

// The variable that names the worker whose run this container belongs to.
// That name is the key its tally rows hold and the key its Job sweeps. Every
// Job that runs a container sets it, and a container that reads none fails.
const libraryWorkerVariable = "LIBRARY_WORKER"

// The variable that names the container itself, which is the pod's own name
// for it. One Job runs its facts as a sequence of containers, each its own
// process counting from zero, so the name is part of the key every tally row
// holds.
const libraryContainerVariable = "LIBRARY_CONTAINER"

// The variable every enricher container reads the refresh and retry times
// from: the Library's spec.refresh and spec.retry as one JSON object, each
// a map of fact name to an RFC 3339 time. The container holds no API
// credential, so the environment is where it reads a Library's field, as it
// reads the ignore list.
const libraryRefreshVariable = "LIBRARY_REFRESH"

// The time of each fact a Library named in one of the two fields, and the
// zero time for every fact it did not.
type refreshTimes map[string]time.Time

// The times that reopen a gap: spec.refresh, which stops every attempt
// before its time from counting, and spec.retry, which stops only the
// attempts before its time that found nothing. Both travel as one value, so
// a container and the reporter read them together.
type reopenTimes struct {
	Refresh refreshTimes `json:"refresh,omitempty"`
	Retry   refreshTimes `json:"retry,omitempty"`
}

// The two times of one fact.
type reopenTime struct {
	refresh, retry time.Time
}

func (t reopenTimes) of(fact string) reopenTime {
	return reopenTime{refresh: t.Refresh[fact], retry: t.Retry[fact]}
}

// A value this image cannot read reopens nothing, because a container
// that read a bad value as a refresh would ask a provider about every
// title of the library.
func parseReopenTimes(raw string) reopenTimes {
	if raw == "" {
		return reopenTimes{}
	}
	read := reopenTimes{}
	if err := json.Unmarshal([]byte(raw), &read); err != nil {
		return reopenTimes{}
	}
	return read
}

// The worker name the close container of a library Job writes its runs row
// under, and the worker every phase counts its tallies under. One row per
// Library, whatever the Job's mode, so the operator reads one entry to know
// whether a Job is in flight after its walk.
const workerEnrich = "enrich"

// The environment an identity container reads its TMDb key from. The
// operator fills it from the Secret a MetadataProvider names, through a
// secretKeyRef, so the container never reads the API server.
const tmdbTokenVariable = "TMDB_TOKEN"

// The facts this image fills, in the order they run. A fact is one gap query,
// one name in a container's LIBRARY_FACTS, and one ledger file in .liken/. A
// container runs one fact or several.
const (
	factProbe    = "probe"
	factIdentity = "identity"
)

// What one attempt left behind. found, candidates, nothing, and fight are
// facts with a date, and the retry interval applies to them. A fight is a
// fact that read its element group on disk, found bytes it did not write, and
// left them; Library status counts it. An error is a provider that was down,
// a key that was refused, or a file that would not open. An error stands for
// its own shorter window, so a fault that lasts is tried again the next day
// and not on every run.
//
// A partial attempt is one a fact that takes the union of its providers
// records when some of them answered and one failed or was not asked,
// because its allowance for the day was spent. The spans the others answered
// are written, and the attempt takes the error window, so the provider that
// gave no answer is asked again the next day. The marks fact records it. A
// result of its own, and not an error, says in the ledger that the answer
// holds data.
//
// The merge of two .contributors/ entries records two results of its own,
// and both are facts with a date. A held merge is a group whose
// contributor.yaml a person edited, so the merge left every entry of it, and
// Library status counts it with the fights. A conflict is a group whose
// entries hold two different ids in one scheme, so they are two people and
// one of them holds a wrong id.
const (
	attemptFound      = "found"
	attemptCandidates = "candidates"
	attemptNothing    = "nothing"
	attemptError      = "error"
	attemptFight      = "fight"
	attemptPartial    = "partial"
	attemptHeld       = "held"
	attemptConflict   = "conflict"
)

// How long an attempt stands before the fact that wrote it asks again. A
// dated fact stands for thirty days, the guess plan 27 records, because
// providers gain ids and art over time. An error stands for a day, so a
// provider that is down or a volume that will not read is asked again the
// next day, and a fault that stands costs one try a day.
// An attempt an item's release date has outlived stands for neither
// window. beforeReleaseClause carries that rule. The marks fact shortens
// the dated window for a work released in the last ninety days, and
// marksgap.go carries that rule.
const (
	defaultRetryInterval = 30 * 24 * time.Hour
	errorRetryInterval   = 24 * time.Hour
)

// The five parameters every gap query binds by number: the library, the
// cutoff a dated attempt stands until, the cutoff an error stands
// until, the refresh time this fact carries, and its retry time.
// A fact the Library's spec.refresh or spec.retry does not name binds a
// time of zero, which every attempt is later than, so the query reads as
// it does with neither field.
//
// A fact whose items carry a release date binds today as a sixth, in the
// form the released column holds, because an attempt made before an item
// was released stands only until that date. A fact whose items carry
// none names no sixth parameter, so it binds none. The marks fact binds two
// more, the cutoffs of its shorter windows, which marksgap.go names. The
// rating.imdb fact binds two more as well, which imdbratinggap.go names. This
// function binds the reporter's pair, and the nfo container binds its own.
func gapParams(fact, library string, now time.Time, reopen reopenTime) []any {
	params := []any{library,
		now.Add(-defaultRetryInterval).Unix(),
		now.Add(-errorRetryInterval).Unix(),
		refreshSeconds(reopen.refresh, now),
		refreshSeconds(reopen.retry, now)}
	if releaseDates(fact) == "" {
		return params
	}
	params = append(params, now.UTC().Format(time.DateOnly))
	if fact == factMarks {
		params = append(params, marksGapParams(now)...)
	}
	if fact == factRatingIMDb {
		params = append(params, imdbRatingGapParams(ratingGapScope{episodes: true})...)
	}
	return params
}

// A refresh or retry time in Unix seconds, and zero where the Library names none or
// names a time that has not come, because a zero time is a large negative
// second that reads as a refresh of the far past. A refresh in the future
// waits for its time and then runs once, where a bound future time would
// reopen the gap on every run until the clock passed it.
func refreshSeconds(refresh, now time.Time) int64 {
	if refresh.IsZero() || refresh.After(now) {
		return 0
	}
	return refresh.Unix()
}

// The attempt window every gap query carries. An item whose last attempt is a
// dated fact inside the retry window is no gap, and an item whose last
// attempt is an error or partial is no gap until the error window has
// passed. The
// library is bound by number and never read off the outer row, because a
// subquery that reads the outer row runs again for every item.
//
// An attempt this fact made before the refresh time does not count, so
// it closes no gap, and neither does an attempt before the retry time that
// found nothing.
func attemptClause(fact, column string) string {
	return column + ` NOT IN (SELECT item FROM attempts WHERE attempts.library = ?1 ` +
		`AND ` + attemptFactColumn + ` = '` + fact + `' AND at >= ?4 AND ` + retriedAttemptCounts("") + ` ` +
		`AND ((result NOT IN ` + retriedResults + ` AND at >= ?2) ` +
		`OR (result IN ` + retriedResults + ` AND at >= ?3)))`
}

// The results that take the error window, as a list SQL reads.
const retriedResults = `('` + attemptError + `', '` + attemptPartial + `')`

// The items this fact attempted before the refresh time, and the items
// whose attempt before the retry time found nothing. They are a gap again
// whatever the fact's own condition says, because the file the fact wrote
// and the rows it made are still there and the point of a refresh or a retry
// is to ask again.
func refreshedClause(fact, column string) string {
	return column + ` IN (SELECT item FROM attempts WHERE attempts.library = ?1 ` +
		`AND ` + attemptFactColumn + ` = '` + fact + `' AND (at < ?4 OR NOT ` + retriedAttemptCounts("") + `))`
}

// Whether an attempt still counts under the retry time bound as ?5: an
// attempt that found its answer always does, and any other result counts
// only from the retry time on. alias is the attempts table's alias with its
// dot, or empty where the query names the table alone.
func retriedAttemptCounts(alias string) string {
	return `(` + alias + `result = '` + attemptFound + `' OR ` + alias + `at >= ?5)`
}

// The items this fact attempted before the item was released, where the
// release date has arrived. A provider that held nothing for a title
// before its release day can hold something after it, so an attempt from
// before the release date stands only until that date, and an attempt
// from on or after it stands for the window its own kind carries.
//
// Both sides of the comparison are text, and both sort as dates: the
// catalog holds a release as an ISO date or as a year alone, and a year
// alone reads as the first day of that year. The subquery reads the
// release date off a join by item, never off the outer row, so SQLite
// builds it once.
func beforeReleaseClause(fact, column string) string {
	releases := releaseDates(fact)
	if releases == "" {
		return ""
	}
	return ` OR ` + column + ` IN (SELECT a.item FROM attempts AS a ` +
		`JOIN (` + releases + `) AS r ON r.library = a.library AND r.item = a.item ` +
		`WHERE a.library = ?1 AND a.` + attemptFactColumn + ` = '` + fact + `' ` +
		`AND r.released != '' AND date(a.at, 'unixepoch') < r.released ` +
		`AND ?6 >= r.released)`
}

// Where the items of one fact carry their release date, as the library,
// the item the fact's attempts key on, and the released column. A fact
// whose items have no release date in the catalog reads as an empty
// string, and the attempt window alone holds its items.
func releaseDates(fact string) string {
	if _, art := artTypes[fact]; art {
		return artReleaseDates(fact)
	}
	if fact == factMarks {
		return marksReleaseDates()
	}
	if fact == factIdentity || fact == factCredits || fact == factAlternateTitles || fact == factKeywords ||
		fact == factTrailer || slices.Contains(nfoFacts, fact) {
		return titleReleaseDates("id")
	}
	return ""
}

// The release date of every movie and every series of one library, keyed
// on the item the fact names: the title's own id, or the file the title's
// art lands in.
func titleReleaseDates(item string) string {
	return `SELECT library, ` + item + ` AS item, released FROM movies WHERE library = ?1 ` +
		`UNION ALL SELECT library, ` + item + `, released FROM series WHERE library = ?1`
}

// The whole tail of a gap query: the fact's own condition for an item
// it has not filled, the refresh that opens an item it did fill, and
// the attempt window that holds an item it tried lately, less the
// attempts the item's own release date has outlived.
// No subquery reads the outer row, so SQLite builds each one once
// for the whole query.
func gapClause(fact, column, missing string) string {
	return `(` + missing + ` OR ` + refreshedClause(fact, column) + `) ` +
		`AND (` + attemptClause(fact, column) + beforeReleaseClause(fact, column) + `)`
}

// The gap query per fact, keyed by fact. Every query binds the library as ?1,
// the cutoff of a dated attempt in Unix seconds as ?2, and the cutoff of an
// error as ?3, and selects the key of each row that needs work, so a count(*)
// over it is the reporter's number and the rows are the container's work list.
//
// Every query binds the fact's refresh time as ?4 and its retry time as ?5.
// A query whose items carry a release date binds today's date as ?6, and no
// other query names a sixth parameter. The marks query names a seventh and an
// eighth, the cutoffs of its shorter windows, and the rating.imdb query names
// a seventh and an eighth of its own.
//
// A probe gap is a present video, audio, or text subtitle file whose probed column is not
// its modified column: no probe has read the file, or the file changed after
// one did. An identity gap is a title missing one of the ids liken keys
// titles on, which includes a title whose id is its folder key. Both
// exclude an item with an attempt inside that attempt's own window. A probe closes its own gap through the probed column,
// which it writes with the streams it read. A probe whose record landed
// nowhere the scanner reads is tried again after the window.
var gapQueries = map[string]string{
	// A video with a length and no tiles beside it.
	factTrickplay: trickplayGapSQL(),
	// A present video the arrival ledger holds no entry for.
	factArrival: arrivalGapSQL(),
	factProbe: `SELECT path FROM files ` +
		`WHERE library = ?1 AND (type IN ('video','audio') OR (type = '` + fileTypeSubtitle + `' AND ` +
		textSubtitleClause() + `)) AND present = 1 ` +
		`AND ` + gapClause(factProbe, "path", `probed != modified`),
	// A title missing one of the ids liken keys titles on.
	factIdentity:             identityGapSQL(),
	factOverview:             nfoGapQuery(factOverview),
	factTagline:              nfoGapQuery(factTagline),
	factCertification:        nfoGapQuery(factCertification),
	factRatingTMDb:           nfoGapQuery(factRatingTMDb),
	factRatingIMDb:           imdbRatingGapQuery(),
	factRatingRottenTomatoes: nfoGapQuery(factRatingRottenTomatoes),
	factRatingMetacritic:     nfoGapQuery(factRatingMetacritic),
	factCredits:              creditsGapQuery(),
	factAlternateTitles:      alternateTitlesGapQuery(),
	factKeywords:             keywordsGapQuery(),
	factPoster:               titleArtGapSQL(factPoster),
	factBackdrop:             titleArtGapSQL(factBackdrop),
	factLogo:                 titleArtGapSQL(factLogo),
	factClearart:             titleArtGapSQL(factClearart),
	factBanner:               titleArtGapSQL(factBanner),
	factLandscape:            titleArtGapSQL(factLandscape),
	factDiscart:              titleArtGapSQL(factDiscart),
	factSeasonPoster:         seasonArtGapSQL(factSeasonPoster),
	factSeasonBanner:         seasonArtGapSQL(factSeasonBanner),
	factEpisodeThumb:         episodeThumbGapSQL(),

	factTrailer: trailerGapQuery(),
	// A title with a trailer this fact can fetch and no trailer file of its own.
	factTrailerFile: trailerFileGapQuery(),
	// A main video of an identified work, asked again once its window passes.
	factMarks: marksGapQuery(),
	// A feature with a length whose cast has a headshot, and no answer yet.
	factAppearances: appearancesGapSQL(),
	// A main video with a text to read and no answer yet.
	factDialogue: dialogueGapSQL(),
	// A main video with a length and no reading yet.
	factTitles: titlesGapSQL(),
	// A film with tiles beside it and no measurement of them.
	factColor: colorGapSQL(),

	// The store of a library with people, where the last ask is a day old.
	factContributorDeaths:    contributorDeathsGapSQL(),
	factContributorIDs:       contributorIDsGapSQL(),
	factContributorBiography: contributorFileGapSQL(factContributorBiography, "biography"),
	factContributorHeadshot:  contributorFileGapSQL(factContributorHeadshot, "headshot"),

	// The entries that hold one id with another entry, and the entries a merge
	// removed that no credit names.
	factContributorMerge: contributorMergeGapSQL(),
	// The titles whose credits name an entry a merge removed.
	factCreditsMove: creditsMoveGapSQL(),
}

// The two counts a person reads on the Library beside the gaps. Waiting
// is the identity attempts that ended in candidates for an item that still
// has no TMDb id, the titles that need a person. Unresolved is the attempts
// that ended in nothing for such an item, the titles TMDb could not name by
// their folder name or by the ids their .nfo file holds. A title with a
// path id has no TMDb id, so both count it as well.
const (
	waitingQuery    = identityCountSQL + `'candidates' AND ` + noTMDbIDClause
	unresolvedQuery = identityCountSQL + `'nothing' AND ` + noTMDbIDClause

	identityCountSQL = `SELECT count(*) FROM attempts WHERE library = ?1 AND ` + attemptFactColumn + ` = 'identity' AND result = `
	noTMDbIDClause   = `item NOT IN (SELECT item FROM aliases WHERE aliases.library = ?1 ` +
		`AND (alias LIKE 'movie:tmdb:%' OR alias LIKE 'series:tmdb:%'))`
)
