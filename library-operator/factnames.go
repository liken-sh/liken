package main

// Every fact the design holds, so the table, the containers, the ledgers, and
// the CRD's own list read one vocabulary. probe and identity are in
// enrich.go, beside the gap queries they carry.

import "slices"

// The facts of the file group, the nfo group, the art group, and the people
// group. A fact is one gap in the catalog, one name in a container's
// LIBRARY_FACTS, and one ledger file in .liken/.
const (
	factArrival   = "arrival"
	factTrickplay = "trickplay"

	factOverview = "overview"
	// The one line a film's card leads with, which is one element of the .nfo
	// file. It is out of the overview, because another program's file can have
	// a plot and no tagline (taglinefact.go).
	factTagline              = "tagline"
	factCertification        = "certification"
	factRatingTMDb           = "rating.tmdb"
	factRatingIMDb           = "rating.imdb"
	factRatingRottenTomatoes = "rating.rottentomatoes"
	factRatingMetacritic     = "rating.metacritic"
	factCredits              = "credits"
	// The other titles of a movie or a series, which search matches. It writes
	// no element of the .nfo file, because Kodi and Jellyfin define none for
	// it, so its list is in its own ledger.
	factAlternateTitles = "alternate-titles"
	// What a movie or a series is about, as tags in the .nfo file. The theme
	// score reads them.
	factKeywords = "keywords"

	factPoster       = "poster"
	factBackdrop     = "backdrop"
	factLogo         = "logo"
	factClearart     = "clearart"
	factBanner       = "banner"
	factLandscape    = "landscape"
	factDiscart      = "discart"
	factSeasonPoster = "season-poster"
	factSeasonBanner = "season-banner"
	factEpisodeThumb = "episode-thumb"

	// The trailer group holds one fact: the trailers a provider names for a
	// title. The fact records ids and links. It plays nothing and downloads
	// nothing.
	factTrailer = "trailer"

	// The marks group holds one fact: where a video file's intro, recap,
	// credits, and preview are, as community databases record them. It is a
	// file fact, keyed on the file's path, because two releases of one work
	// place the same span at different times.
	factMarks = "marks"

	// The trailerfile fact pulls one of those links into a file beside the
	// title. It asks no provider, so it is out of factVocabulary. It is in
	// spec.refresh and spec.retry, as unservedFacts says.
	factTrailerFile = "trailerfile"

	// The appearances fact names the credited people on screen at each
	// second of a feature. It runs in a worker Job of its own and asks no
	// provider, so it is out of factVocabulary. It is in spec.refresh and
	// spec.retry, as unservedFacts says.
	factAppearances = "appearances"

	// The titles fact reads the text on screen in the last minutes of a
	// video, which is what the end titles are placed from (plan 96). It runs
	// in a worker Job of its own and asks no provider, so it is out of
	// factVocabulary. It is in spec.refresh and spec.retry, as unservedFacts
	// says.
	factTitles = "titles"

	// The color fact measures from a film's trickplay tiles whether it is in
	// black and white (plan 112). It asks no provider, so it is out of
	// factVocabulary. It is in spec.refresh and spec.retry, as unservedFacts
	// says.
	factColor = "color"
	// The dialogue fact reads the words spoken in a video into a text file
	// that a screen can search (plan 111). It asks no provider, so it is out
	// of factVocabulary. It is in spec.refresh and spec.retry, as
	// unservedFacts says.
	factDialogue = "dialogue"

	// Who of the library's people died lately, by Wikidata. It writes no
	// date. Its list opens the ids gap of each person on it.
	factContributorDeaths    = "contributor.deaths"
	factContributorIDs       = "contributor.ids"
	factContributorBiography = "contributor.biography"
	factContributorHeadshot  = "contributor.headshot"

	// Two gaps that join two entries of .contributors/ that hold one id. The
	// contributor.ids fact runs the merge gap, and the credits fact runs the
	// move gap, because each of them is the one writer of the files its gap
	// changes. Neither gap asks a provider of its own, so both are out of
	// factVocabulary and out of spec.refresh, and gapFact names the fact
	// whose container runs each one.
	factContributorMerge = "contributor.merge"
	factCreditsMove      = "credits.move"
)

// The fact whose container runs a gap. A gap that is also a fact runs in its
// own container. The operator reads a gap's work through this fact, so a
// merge counts as work only where a source serves contributor.ids.
func gapFact(gap string) string {
	switch gap {
	case factContributorMerge:
		return factContributorIDs
	case factCreditsMove:
		return factCredits
	}
	return gap
}

// The gaps that run in the container of another fact. gapFact names that fact.
var containedGaps = []string{factContributorMerge, factCreditsMove}

// Every gap a phase reads: the gap of each fact it runs, then each contained
// gap whose fact the phase runs. A phase whose only work is a merge or a
// credit move must still see that work, both in the operator's check and in
// its own loop.
func phaseGapNames(facts []string) []string {
	names := slices.Clone(facts)
	for _, gap := range containedGaps {
		if slices.Contains(facts, gapFact(gap)) {
			names = append(names, gap)
		}
	}
	return names
}

// Every fact a MetadataProvider may name, in the order the groups run. The
// CRD's spec.facts enum holds the same names, and a test reads the two
// against each other, so a person cannot name a fact the operator does not
// hold. spec.refresh takes one time for each of these, and one more for the
// walk below.
var factVocabulary = []string{
	factProbe,
	factArrival,
	factTrickplay,
	factIdentity,
	factOverview,
	factTagline,
	factCertification,
	factRatingTMDb,
	factRatingIMDb,
	factRatingRottenTomatoes,
	factRatingMetacritic,
	factCredits,
	factAlternateTitles,
	factKeywords,
	factPoster,
	factBackdrop,
	factLogo,
	factClearart,
	factBanner,
	factLandscape,
	factDiscart,
	factSeasonPoster,
	factSeasonBanner,
	factEpisodeThumb,
	factTrailer,
	factMarks,
	factContributorDeaths,
	factContributorIDs,
	factContributorBiography,
	factContributorHeadshot,
}

// The one refresh target that is not a fact. A time under this key asks for
// one full walk of the library, and a walk that starts at or after the time
// answers it. The word is the scan worker's own, so a person reads the
// request, the Job, and the runs row as one thing.
const refreshWalk = "scan"

// The facts a person may ask again for, though no provider serves them. The
// trailerfile, color, and dialogue facts each run in a phase of the library Job. The appearances and
// titles facts each run in a worker Job, and each keeps its answer until the
// file changes, so a refresh is how a new release of its tool reaches the
// videos it answered, and a retry is how a fix to the tool reaches the videos
// it failed on. The library Job writes the reopened videos into the worker's
// list, so a refresh or a retry of one of these is a cause for a library Job
// as a fact's is.
var unservedFacts = []string{factTrailerFile, factAppearances, factTitles, factColor, factDialogue}

// Every key spec.retry accepts: the facts, then the facts no provider
// serves. The walk records no attempt, so there is nothing of it to retry.
// The CRD's retry rule holds these names, and a test reads the two together.
var retryVocabulary = append(slices.Clone(factVocabulary), unservedFacts...)

// Every key spec.refresh accepts: the keys of spec.retry, then the walk. The CRD's refresh rule holds these names, and a test reads the two
// together.
var refreshVocabulary = append(slices.Clone(retryVocabulary), refreshWalk)

// Whether a refresh target is work a Job's container runs: a fact's gap, or
// the list of a worker's fact that the library Job writes. The walk is not, so
// the code that hands spec.refresh to an enricher, or reads it for an
// enrichment cause, skips it.
func isContainerFact(name string) bool {
	return slices.Contains(factVocabulary, name) || slices.Contains(unservedFacts, name)
}
