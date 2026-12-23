package main

// The nfo facts this wave fills, the list an .nfo file answers, and the gap
// query each fact works from. The full fact vocabulary is in factnames.go.
// These names are the ones the nfo container runs today.

import (
	"slices"
	"strings"
)

// The nfo facts this image runs today, in the order the container names them
// in LIBRARY_FACTS. overview runs first because it writes the elements every
// other reader looks for.
var nfoFacts = []string{
	factOverview, factTagline, factCertification,
	factRatingTMDb, factRatingIMDb, factRatingRottenTomatoes, factRatingMetacritic,
	factCredits,
}

// The facts the nfo container runs: the nfo facts, then two with a run of
// their own. The alternate titles write no element of the .nfo file and read
// IMDb's datasets as the rating and the credits do. The keywords write one
// element at a time, where an nfo fact owns its whole group.
var nfoContainerFacts = append(slices.Clone(nfoFacts), factAlternateTitles, factKeywords)

// The container that fills the .nfo body, which is the phase a person reads
// in kubectl get pod.
const nfoContainerName = "nfo"

// The nfo facts the Library's own sources serve, in the order the group runs
// them. A Library whose sources hold one provider asks for what that provider
// serves and no more.
func servedNFOFacts(library *Library, providers providerSet) []string {
	var served []string
	for _, fact := range nfoContainerFacts {
		if providers.serving(library.Metadata.Namespace, library.Spec.Sources, fact) != nil {
			served = append(served, fact)
		}
	}
	return served
}

// How the list is written into the nfo_facts column: every name wrapped in
// commas, so instr() matches a whole name and never a prefix of one. An empty
// list is an empty string.
const nfoFactSeparator = ","

func nfoFactList(facts []string) string {
	if len(facts) == 0 {
		return ""
	}
	return nfoFactSeparator + strings.Join(facts, nfoFactSeparator) + nfoFactSeparator
}

// Which nfo facts an .nfo file already answers, read from the elements the .nfo
// file holds. The scanner writes the answer into the nfo_facts column. The lead
// element of each group is the test: an .nfo file that holds the plot holds the
// group the overview fact wrote.
//
// The credits fact is not in this map. The people are the point of the fact,
// and an .nfo file's actors say nothing about credits.yaml or the
// .contributors/ entries, so the credits gap reads the credits table instead.
func nfoFactsAnswered(plot, tagline, certification string, ratings []nfoRating) string {
	held := map[string]bool{
		factOverview:      strings.TrimSpace(plot) != "",
		factTagline:       strings.TrimSpace(tagline) != "",
		factCertification: strings.TrimSpace(certification) != "",
	}
	for fact, site := range ratingSites {
		held[fact] = ratingNamed(ratings, site.name) != nil
	}
	var answered []string
	for _, fact := range nfoFacts {
		if held[fact] {
			answered = append(answered, fact)
		}
	}
	return nfoFactList(answered)
}

// The gap query of one nfo fact. A title with no provider id is not a gap,
// because a fact cannot ask about a title no provider has named, and the
// identity fact fills that gap first. The query reads nfo_facts with instr(),
// and it excludes a title with an attempt inside that attempt's own window.
func nfoGapQuery(fact string) string {
	return `SELECT id FROM (` +
		`SELECT library, id, nfo_facts FROM movies WHERE id NOT LIKE 'movie:path:%' ` +
		`UNION ALL SELECT library, id, nfo_facts FROM series WHERE id NOT LIKE 'series:path:%') AS items ` +
		`WHERE library = ?1 AND ` + gapClause(fact, "id",
		`instr(nfo_facts, '`+nfoFactSeparator+fact+nfoFactSeparator+`') = 0`)
}

// The credits gap, which is the one nfo gap that does not read nfo_facts: a
// title with a provider id whose credits.yaml is not there yet, which the
// catalog holds as no row in the credits table, whatever actors the .nfo file
// holds. The attempt window is every other query's own.
func creditsGapQuery() string {
	return `SELECT id FROM (` +
		`SELECT library, id FROM movies WHERE id NOT LIKE 'movie:path:%' ` +
		`UNION ALL SELECT library, id FROM series WHERE id NOT LIKE 'series:path:%') AS items ` +
		`WHERE library = ?1 AND ` + gapClause(factCredits, "id",
		`id NOT IN (SELECT item FROM credits WHERE credits.library = ?1)`)
}

// The count of fights every fact of one library recorded, with the entries a
// merge left because a person edited them. The reporter publishes it and the
// operator folds it into Library status.
const fightsQuery = `SELECT count(*) FROM attempts WHERE library = ? ` +
	`AND result IN ('` + attemptFight + `', '` + attemptHeld + `')`
