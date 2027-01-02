package main

// phasefacts.go is the facts of the three phases that run several: nfo, art,
// and contributors. Each phase runs the facts that the Library's own sources
// serve, in the order of its list. A Library whose sources hold one provider
// asks for what that provider serves and no more.

import "slices"

// The facts of the nfo phase. overview runs first because it writes the
// elements every other fact looks for. The alternate titles write no element of
// the .nfo file, and read IMDb's datasets as the rating and the credits do. The
// keywords write one element at a time, where each fact before them owns its
// whole group.
var nfoContainerFacts = []string{
	factOverview, factTagline, factCertification,
	factRatingTMDb, factRatingIMDb, factRatingRottenTomatoes, factRatingMetacritic,
	factCredits, factAlternateTitles, factKeywords,
}

func servedNFOFacts(library *Library, providers providerSet) []string {
	return servedFacts(library, providers, nfoContainerFacts)
}

// The facts of the art phase: the title's own art first, then the season's,
// then the episode's.
var artFactNames = []string{
	factPoster, factBackdrop, factLogo, factClearart, factBanner,
	factLandscape, factDiscart, factSeasonPoster, factSeasonBanner, factEpisodeThumb,
}

// A disc is a movie's, so a library of series never asks for one.
func servedArtFacts(library *Library, providers providerSet) []string {
	served := servedFacts(library, providers, artFactNames)
	if library.Spec.Kind == libraryKindMovies {
		return served
	}
	return slices.DeleteFunc(served, func(fact string) bool { return fact == factDiscart })
}

// The facts that fill one person's entry in .contributors/. The ids run first,
// because the ids are what a later provider of a biography or a headshot keys
// on.
var contributorFactNames = []string{factContributorIDs, factContributorBiography, factContributorHeadshot}

// The people facts, where a Ready source serves any of them. The recent
// deaths come first, because the ids fact confirms the people they list. A
// source that serves the deaths alone runs no phase, because no source would
// confirm them.
func servedContributorFacts(library *Library, providers providerSet) []string {
	if providers.servingAny(library.Metadata.Namespace, library.Spec.Sources, contributorFactNames) == nil {
		return nil
	}
	if providers.serving(library.Metadata.Namespace, library.Spec.Sources, factContributorDeaths) == nil {
		return contributorFactNames
	}
	return append([]string{factContributorDeaths}, contributorFactNames...)
}

// The facts of a list that a Ready source of this Library serves.
func servedFacts(library *Library, providers providerSet, facts []string) []string {
	var served []string
	for _, fact := range facts {
		if providers.serving(library.Metadata.Namespace, library.Spec.Sources, fact) != nil {
			served = append(served, fact)
		}
	}
	return served
}
