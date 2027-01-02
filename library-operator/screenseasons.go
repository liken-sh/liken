package main

// screenseasons.go is spec.seasons of a Catalog: which themes of the calendar
// a screen offers, and between which dates. The media browser reads no
// Kubernetes object, so the operator writes the list into its environment.

import "encoding/json"

// The variable that carries the seasons into a browser, as a JSON list. A
// Catalog with no season sets no variable, and the browser draws no strip of
// a season.
const seasonsVariable = "LIBRARY_SEASONS"

// One season of a Catalog: a theme, and the first and the last day it is
// offered. A day is an MM-DD, or a count of days from a holiday that moves,
// such as thanksgiving+1. The browser finds the holiday, because a screen can
// run from one year into the next. A season whose from is after its to crosses
// the new year.
type CatalogSeason struct {
	Theme string `json:"theme"`
	From  string `json:"from"`
	To    string `json:"to"`
}

// The themes of the calendar that the program scores titles for, and the
// heading of the strip of each. The words that point at a theme are in
// programs/, and the schema of the Catalog lists the same themes.
const (
	themeChristmas    = "christmas"
	themeHalloween    = "halloween"
	themeThanksgiving = "thanksgiving"
	themeNewYear      = "newyear"
	themeValentine    = "valentine"
	themeEaster       = "easter"
	themeSummer       = "summer"
)

var seasonNames = map[string]string{
	themeChristmas:    "Christmas",
	themeHalloween:    "Halloween",
	themeThanksgiving: "Thanksgiving",
	themeNewYear:      "New Year",
	themeValentine:    "Valentine's Day",
	themeEaster:       "Easter",
	themeSummer:       "Summer blockbusters",
}

// The seasons of a Catalog that names none. The schema has the same default,
// and this one serves a Catalog stored before the schema had the field.
var defaultSeasons = []CatalogSeason{
	{Theme: themeChristmas, From: "12-01", To: "12-26"},
	{Theme: themeValentine, From: "02-07", To: "02-14"},
	{Theme: themeSummer, From: "06-15", To: "08-31"},
	{Theme: themeHalloween, From: "10-01", To: "10-31"},
}

// One season as the browser reads it, with the heading of its strip.
type screenSeason struct {
	Theme string `json:"theme"`
	Name  string `json:"name"`
	From  string `json:"from"`
	To    string `json:"to"`
}

// screenSeasons answers the value of the variable, or empty for a Catalog
// that turns the seasons off with an empty list. A theme this operator does
// not know has no rows, so it is left out.
func screenSeasons(catalog *NamespaceCatalog) string {
	if catalog == nil {
		return ""
	}
	seasons := catalog.Spec.Seasons
	if seasons == nil {
		seasons = defaultSeasons
	}
	var shown []screenSeason
	for _, season := range seasons {
		if name, known := seasonNames[season.Theme]; known {
			shown = append(shown, screenSeason{Theme: season.Theme, Name: name, From: season.From, To: season.To})
		}
	}
	if len(shown) == 0 {
		return ""
	}
	// A list of strings always encodes.
	encoded, _ := json.Marshal(shown)
	return string(encoded)
}
