package main

// titles.go invents the names of the library: titles of films, series, and
// episodes, and the people in their credits. Every name comes from the seed,
// so each run makes the same library.

import (
	"fmt"
	"math/rand/v2"
	"strings"
)

var (
	nameAdjectives = []string{"Amber", "Hollow", "Paper", "Crimson", "Distant", "Velvet", "Broken", "Silent", "Copper", "Winter",
		"Gilded", "Restless", "Salted", "Borrowed", "Ninth", "Sunken", "Patient", "Electric", "Forgotten", "Tidal"}
	nameNouns = []string{"Lantern", "Harbor", "Orchard", "Compass", "Meridian", "Sparrow", "Foundry", "Ledger", "Cathedral", "Ferry",
		"Almanac", "Quarry", "Telegraph", "Glacier", "Carousel", "Viaduct", "Pharmacy", "Monsoon", "Lighthouse", "Archive"}
	nameTails = []string{"", "", "", " of Morrow", " in Exile", ": Part Two", " & Sons", " at Low Tide", " II", " Without End", "'s Wake",
		", Actually", " - Redux", " (Live)", "?", "!"}
	personFirst = []string{"Mara", "Ilse", "Owen", "Tess", "Bo", "Renée", "Søren", "Ayşe", "Łucja", "Zoë", "Ruth", "Dale", "José", "Ngọc", "Ada", "Cal"}
	personLast  = []string{"Quill", "Marr", "Hale", "Calder", "Reyes", "Ångström", "Ferris", "O'Dell", "Fenwick-Lowe", "Arlo", "Çelik", "Müller", "Vance", "Nowak", "Sorel", "Pike"}
)

// The titles that a rule for names can read wrongly. Each has a place at the
// start of the library, so the small library has all of them.
var hardTitles = []string{
	"İstanbul Geceleri",       // a capital I with a dot, which has two lower-case characters in Unicode
	"ΟΔΟΣ ΤΗΣ ΣΕΛΗΝΗΣ",        // capitals that end in a sigma
	"Amélie's Détour",         // accents in one character each
	"Cafe\u0301 Noir",         // an accent in a character of its own
	"夜の灯台",                    // no case, no spaces
	"Полночный паром",         // Cyrillic
	"منارة المساء",            // right to left
	"ǅungla",                  // a title-case character
	"Straße der Uhren",        // ß, which has no one capital
	"2047",                    // only a year
	"1917 Lanterns",           // starts with a year
	"The The",                 // an article and nothing else
	"A",                       // one letter
	"An Hour",                 // an article
	"L'Heure Verte",           // an article with an apostrophe
	"100% Wolf & <Daughter>",  // characters that XML and JSON write in another way
	`The "Quoted" Man`,        // quotation marks
	"Tab\tand  Two Spaces",    // spaces that a rule can join
	"Emoji 🎬 Night",           // outside the first plane of Unicode
	"x264 the Movie",          // a word of a release name
	"Season 2",                // a word of a folder of a season
	"Ж",                       // one letter of another script
	"Ｗｉｄｅ Ｌｅｔｔｅｒｓ",            // full-width letters
	"ﬁnal ﬂight",              // ligatures
	"Ends with a Dot.",        // a folder that ends in a dot
	"Extras",                  // the name of a folder of extras
	"Ⅻ Hours",                 // a number in one character
	"Kelvin K and Ångström Å", // signs that fold to other letters
	"Comma, The",              // an article at the end
	"_underscored_name_",      // underscores
	"[Bracketed] Title",       // brackets that hold no year
	"Zero\u200bWidth",         // a character with no width
}

func inventedTitle(rng *rand.Rand, n int) string {
	if n < len(hardTitles) {
		return hardTitles[n]
	}
	title := pick(rng, nameAdjectives) + " " + pick(rng, nameNouns) + pick(rng, nameTails)
	if rng.IntN(3) == 0 {
		title = "The " + title
	}
	// The number keeps titles apart in a library with more titles than the
	// words can make.
	if n >= 120 || rng.IntN(4) == 0 {
		title += fmt.Sprintf(" %d", n)
	}
	return title
}

func pick[T any](rng *rand.Rand, from []T) T { return from[rng.IntN(len(from))] }

// A person of the credits, with what each provider says about them.
type person struct {
	Name      string
	TMDb      int
	IMDb      string
	Born      string
	Died      string
	Biography string
	Headshot  bool
}

func inventPeople(rng *rand.Rand, count int) []person {
	people := make([]person, count)
	for n := range people {
		one := person{
			Name: pick(rng, personFirst) + " " + pick(rng, personLast), TMDb: 5000 + n, IMDb: fmt.Sprintf("nm%07d", 9100000+n),
			Born: fmt.Sprintf("%d-%02d-%02d", 1920+rng.IntN(80), 1+rng.IntN(12), 1+rng.IntN(28)), Headshot: rng.IntN(4) != 0,
		}
		switch n % 9 {
		case 1:
			one.Died = fmt.Sprintf("%d-%02d-%02d", 2001+rng.IntN(20), 1+rng.IntN(12), 1+rng.IntN(28))
		case 2:
			one.Died = "2029-12-20" // some days before the clock of a run
		case 3:
			one.IMDb = ""
		case 4:
			one.Born = ""
		case 5:
			one.Name = people[n-1].Name // two people of one name
		}
		if n%5 != 0 {
			one.Biography = fmt.Sprintf("%s was born by the sea.\n\nThey \"never\" left it — until <%d>.", one.Name, n)
		}
		people[n] = one
	}
	return people
}

// plain is a title as a file name can hold it.
func plain(title string) string {
	return strings.NewReplacer("/", "-", "\t", " ", "?", "", ":", " -").Replace(title)
}
