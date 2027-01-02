package main

// imdbdatasets.go names the IMDb dataset files and the facts that read them.
// IMDb publishes no API. It publishes a set of gzipped TSV files at
// datasets.imdbws.com and replaces each file every day. The files are for
// personal and non-commercial use, so no image carries them: the operator's
// check reads their headers, and a container of a library Job downloads the
// files it needs.

import (
	"slices"
)

// The address IMDb serves the datasets from. A test replaces it through the
// operator's providerBases and the container's IMDB_ENDPOINT.
const imdbDatasetsBase = "https://datasets.imdbws.com"

// The dataset files a fact reads. Each name is the file's name at IMDb with
// no .tsv.gz suffix.
const (
	datasetTitleRatings    = "title.ratings"
	datasetTitleEpisode    = "title.episode"
	datasetTitlePrincipals = "title.principals"
	datasetNameBasics      = "name.basics"
	datasetTitleAkas       = "title.akas"
)

// The files each served fact reads, in the order a run reads them. The rating
// reads title.episode first, because an episode with no IMDb id takes its id
// from that file, and the read of title.ratings keeps only the ids it holds.
// The credits read title.principals first, because it names the people whose
// names name.basics holds.
var datasetsOfFact = map[string][]string{
	factRatingIMDb:      {datasetTitleEpisode, datasetTitleRatings},
	factCredits:         {datasetTitlePrincipals, datasetNameBasics},
	factAlternateTitles: {datasetTitleAkas},
}

// Every file the given facts read, in the order of the table, with no file
// named twice.
func datasetsFor(facts []string) []string {
	var files []string
	for _, fact := range facts {
		for _, file := range datasetsOfFact[fact] {
			if !slices.Contains(files, file) {
				files = append(files, file)
			}
		}
	}
	return files
}

// The address of one file.
func datasetURL(base, name string) string {
	return base + "/" + name + ".tsv.gz"
}
