package main

// Another program can take a rating out of a title's .nfo file. Radarr and
// Sonarr write the whole file again on their own schedule. Radarr has no
// element for the Metacritic rating, and Sonarr drops the IMDb rating of an
// episode. So each rating fact keeps the score in its ledger too, where it is
// the only writer, and the walk takes a score from there when the .nfo file
// holds none for that site.
//
// A score in the .nfo file comes first. A person or another tool put it there
// after the fact last wrote, and the write rule leaves it alone.

import (
	"maps"
	"strings"
)

// One entry of a rating fact's ledger, with the item it rates.
type keptRating struct {
	item  string
	fact  string
	entry likenItem
}

// The entries of one rating ledger that say the fact wrote a rating. An entry
// of an episode can hold an IMDb id alone, and it rates nothing.
func (s likenDir) keptRatings(fact string, ledger likenLedger) []keptRating {
	if _, rates := ratingSites[fact]; !rates {
		return nil
	}
	var kept []keptRating
	for _, entry := range ledger.Items {
		if item := s.itemOf(fact, entry.Path); item != "" && entry.Wrote != "" {
			kept = append(kept, keptRating{item: item, fact: fact, entry: entry})
		}
	}
	return kept
}

// ratedRow is what one movie, series, or episode row holds about ratings.
type ratedRow struct {
	ratings  *map[string]float64
	ids      providerIDs
	answered string
}

// fillRatings adds each kept score to the row it rates, and drops the kept
// entries. It answers the attempts to leave out: the .nfo file lost the
// rating, and the ledger holds no score to use in its place. Each of those
// facts asks its provider again, and the score it then records keeps this
// from happening twice.
func (r *walkResult) fillRatings() map[attemptKey]bool {
	rows := map[string]ratedRow{}
	for at := range r.movies {
		row := &r.movies[at]
		rows[row.Id] = ratedRow{&row.Body.Ratings, row.Body.ProviderIDs, row.NFOFacts}
	}
	for at := range r.series {
		row := &r.series[at]
		rows[row.Id] = ratedRow{&row.Body.Ratings, row.Body.ProviderIDs, row.NFOFacts}
	}
	for at := range r.episodes {
		row := &r.episodes[at]
		rows[row.Id] = ratedRow{&row.Body.Ratings, row.Body.ProviderIDs, row.NFOFacts}
	}
	gone := map[attemptKey]bool{}
	for _, kept := range r.keptRatings {
		row, held := rows[kept.item]
		if !held {
			continue
		}
		filled := withKeptRating(*row.ratings, row.ids, kept.fact, kept.entry)
		*row.ratings = filled
		inNFO := strings.Contains(row.answered, nfoFactSeparator+kept.fact+nfoFactSeparator)
		if filled[ratingSites[kept.fact].name] == 0 && !inNFO {
			gone[attemptKey{Item: kept.item, Fact: kept.fact}] = true
		}
	}
	r.keptRatings = nil
	return gone
}

// withKeptRating answers the ratings of an item with the ledger's score for
// one site added, where the .nfo file held none. A score whose ids name
// another title is not used: a person corrected the id after the fact asked.
func withKeptRating(held map[string]float64, ids providerIDs, fact string, entry likenItem) map[string]float64 {
	name := ratingSites[fact].name
	if held[name] != 0 || entry.Rating == nil || entry.Rating.Value <= 0 || idsDisagree(ids, entry.ID) {
		return held
	}
	filled := maps.Clone(held)
	if filled == nil {
		filled = map[string]float64{}
	}
	filled[name] = entry.Rating.Value
	return filled
}

// Whether two sets of ids name one database with two different ids.
func idsDisagree(one, other providerIDs) bool {
	for provider, id := range one {
		if id != "" && other[provider] != "" && other[provider] != id {
			return true
		}
	}
	return false
}
