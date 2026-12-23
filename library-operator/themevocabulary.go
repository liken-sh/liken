package main

// themevocabulary.go is the list of the themes of the calendar and the words
// that point at each one. A theme has words for titles, plots, taglines, and
// dialogue, and a second list for keywords, because a keyword names a subject
// and a plot mentions one. The other themes are the household's subgenres,
// which come from its Catalog (subgenres.go).

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	themeChristmas    = "christmas"
	themeHalloween    = "halloween"
	themeThanksgiving = "thanksgiving"
	themeNewYear      = "newyear"
	themeValentine    = "valentine"
	themeEaster       = "easter"
	themeSummer       = "summer"
)

// The version of the phrases below. A count of subtitle lines is stored with
// the version it was made under, so a change to any phrase raises this number
// and the counts are made again.
const themeVocabularyVersion = 1

// One theme that belongs to a time of the year.
type seasonTheme struct {
	theme string
	name  string
	// The words in a title, a plot, a tagline, or a line of dialogue.
	phrases phraseList
	// The keywords about the season, and the keywords for an object of it, such
	// as a Christmas tree, which many films have with no more to do with the day.
	keywords, objects *regexp.Regexp
	// The release dates that support another signal, as MM-DD.
	from, to string
}

var seasonThemes = []seasonTheme{
	{
		theme: themeChristmas, name: "Christmas", from: "11-20", to: "12-31",
		phrases: phrasesOf(`christmas(?:time)?|x-?mas|santa claus|santa's|kris kringle|noël|weihnacht(?:en|s\p{L}*)|` +
			`navidad|natale|kerst(?:mis|feest)?|рождеств\p{L}+|クリスマス`),
		keywords: wholeWords(`christmas(?:time|tide)?(?: .*)?|(?:father|first|white) christmas|santa claus|xmas(?: .*)?`),
		objects: wholeWords(`christmas (?:trees?|lights|part(?:y|ies)|presents?|gifts?|cards?|dinner|decorations|music|songs|` +
			`cookies|carols?|crackers|pudding|food|parade|concert|bonus)|xmas card`),
	},
	{
		theme: themeHalloween, name: "Halloween", from: "10-10", to: "11-05",
		phrases:  phrasesOf(`hallowe'?en|trick[- ]or[- ]treat(?:ing|ers?)?|jack-?o'?-?lanterns?|great pumpkin`),
		keywords: wholeWords(`halloween(?: (?:film|horror|night|party|special))?|trick or treat(?:ing)?`),
		objects:  wholeWords(`halloween costumes?|jack[- ]o[- ]lanterns?`),
	},
	{
		theme: themeThanksgiving, name: "Thanksgiving", from: "11-08", to: "11-30",
		phrases:  phrasesOf(`thanksgivings?`),
		keywords: wholeWords(`thanksgiving(?: (?:day|dinner|special))?`),
	},
	{
		theme: themeNewYear, name: "New Year", from: "12-26", to: "01-07",
		phrases:  phrasesOf(`new year'?s(?: eve| day)?|auld lang syne`),
		keywords: wholeWords(`(?:happy )?new year|new year'?s (?:eve|day|party)`),
	},
	{
		theme: themeValentine, name: "Valentine's Day", from: "02-01", to: "02-16",
		phrases:  phrasesOf(`valentine'?s day`),
		keywords: wholeWords(`(?:happy )?valentine'?s day|valentines`),
	},
	{
		theme: themeEaster, name: "Easter", from: "03-15", to: "04-25",
		phrases:  phrasesOf(`easter (?:sunday|bunny|eggs?|egg hunt)|easter`),
		keywords: wholeWords(`easter(?: (?:sunday|bunny|rabbit))?`),
		objects:  wholeWords(`easter eggs?(?: hunt)?`),
	},
	{
		theme: themeSummer, name: "Summer blockbusters", from: "05-15", to: "08-31",
		phrases: phraseList{
			phrases: phrasesOf(`summer (?:vacation|camp|holidays?|break|trip|job|house)|spring break|` +
				`beach(?:es)? (?:house|town|party|resort)|fourth of july|4th of july|summer(?:time)?`).phrases,
			passing: datedSummer,
		},
		keywords: wholeWords(`summer(?:time)?|summer (?:adventure|break|camp|cottage|days?|heat|holidays?|house|job|` +
			`nights?|parties|resort|romance|setting|vacation)|beach|beach (?:bar|bum|house|life|party|resort|romance|` +
			`setting|town|vacation|volleyball|wedding)|surfing|vacation|spring break|(?:fourth|4th) of july|independence day`),
	},
}

// wholeWords matches a keyword from its first letter to its last.
func wholeWords(pattern string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)^(?:` + pattern + `)$`)
}

// The phrases of one theme. A match stands only between two word boundaries,
// and an apostrophe or a hyphen before it joins it to the word before, so
// "Father-Christmas-like" and "O'Easter" match nothing.
type phraseList struct {
	phrases *regexp.Regexp
	// Whether a match only names a time in passing, from the text on each side
	// of it. A theme with no such reading has none.
	passing func(match, before, after string) bool
}

// Go's regular expressions have no lookbehind, so the boundary on each side is
// part of the match, and the phrase itself is its one group.
func phrasesOf(pattern string) phraseList {
	return phraseList{phrases: regexp.MustCompile(
		`(?i)(?:^|[^\p{L}\p{N}_'’-])(` + pattern + `)(?:$|[^\p{L}\p{N}_])`)}
}

// find answers the first phrase of the list in a text, as the text spells it.
func (l phraseList) find(text string) (string, bool) {
	for from := 0; from < len(text); {
		at := l.phrases.FindStringSubmatchIndex(text[from:])
		if at == nil {
			return "", false
		}
		start, end := from+at[2], from+at[3]
		if l.passing == nil || !l.passing(text[start:end], text[:start], text[end:]) {
			return text[start:end], true
		}
		from = end
	}
	return "", false
}

var summerOfAYear = regexp.MustCompile(`^ of (?:19|20|'|’)\d\d`)

// "The summer of 1968" is a date and "last summer" is a past event. Neither
// says that the story is a summer one.
func datedSummer(match, before, after string) bool {
	if !strings.EqualFold(match, "summer") && !strings.EqualFold(match, "summertime") {
		return false
	}
	return summerOfAYear.MatchString(after) || endsWithWord(before, "last") || endsWithWord(before, "of")
}

// Whether a text ends with one word and one space.
func endsWithWord(text, word string) bool {
	text, spaced := strings.CutSuffix(text, " ")
	if !spaced || len(text) < len(word) || !strings.EqualFold(text[len(text)-len(word):], word) {
		return false
	}
	before, _ := utf8.DecodeLastRuneInString(text[:len(text)-len(word)])
	return !unicode.IsLetter(before)
}
