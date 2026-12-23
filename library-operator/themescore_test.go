package main

// What these tests read: which themes a title is a member of, from the title,
// the plot, the tagline, the tags, the release date, the genres, the votes,
// and the counted dialogue.

import (
	"slices"
	"testing"
)

// The themes of one title, by slug, with their scores.
func scoresOf(subject themeSubject) map[string]int {
	scores := map[string]int{}
	for _, row := range scoreThemes(subject) {
		scores[row.Theme] = row.Score
	}
	return scores
}

// One count of a subtitle file, for one theme.
func spokenOf(theme string, lines, tenths int) []dialogueEvidence {
	return []dialogueEvidence{{Vocabulary: themeVocabularyVersion,
		Themes: map[string]dialogueSpread{theme: {Lines: lines, Tenths: tenths}}}}
}

func TestATitleIsAMemberOfASeasonWhenItsSignalsAgree(t *testing.T) {
	cases := []struct {
		name    string
		subject themeSubject
		theme   string
		score   int
	}{
		{"a title that names the day", themeSubject{kind: "movies", title: "A Christmas in Millbrook"},
			themeChristmas, 4},
		{"a class and dialogue through the whole film, with nothing in the title or the plot",
			themeSubject{kind: "movies", title: "Tower Nine", plot: "A detective is trapped in a tower.",
				released: "1988-07-15", tags: []themeTag{{"christmas film", true}},
				dialogue: spokenOf(themeChristmas, 21, 9)}, themeChristmas, 8},
		{"one stray mention in the plot", themeSubject{kind: "movies", title: "The Long Road",
			plot: "He has not been home since Christmas."}, themeChristmas, 0},
		{"a stray mention and a release in the season", themeSubject{kind: "movies", title: "The Long Road",
			plot: "He has not been home since Christmas.", released: "2001-12-14"}, themeChristmas, 0},
		{"a few lines close together", themeSubject{kind: "movies", title: "The Long Road",
			dialogue: spokenOf(themeChristmas, 9, 2)}, themeChristmas, 0},
		{"a keyword alone", themeSubject{kind: "movies", title: "The Long Road",
			tags: []themeTag{{"christmas", false}}}, themeChristmas, 0},
		{"a keyword and a release in the season", themeSubject{kind: "movies", title: "The Long Road",
			tags: []themeTag{{"Christmas", false}}, released: "2001-12-14"}, themeChristmas, 4},
		{"a keyword for an object, the plot, and the date", themeSubject{kind: "movies", title: "The Long Road",
			tags: []themeTag{{"christmas tree", false}}, plot: "A Christmas party goes wrong.",
			released: "2001-12-14"}, themeChristmas, 4},
		{"an episode with a plot and an air date", themeSubject{kind: "episodes", title: "Snowed In",
			plot: "The family misses Christmas.", released: "1994-12-12"}, themeChristmas, 4},
		{"a plot about more than one", themeSubject{kind: "episodes", title: "Six Dinners",
			plot: "The friends remember their worst Thanksgivings.", released: "1998-11-19"}, themeThanksgiving, 4},
		{"a December release alone", themeSubject{kind: "movies", title: "The Long Road",
			released: "2001-12-14"}, themeChristmas, 0},
		{"a release across the new year", themeSubject{kind: "episodes", title: "Countdown",
			plot: "The bar opens on New Year's Eve.", released: "1994-01-03"}, themeNewYear, 4},
		{"a year alone is no date", themeSubject{kind: "episodes", title: "Countdown",
			plot: "The bar opens on New Year's Eve.", released: "1994"}, themeNewYear, 0},
		{"a horror film", themeSubject{kind: "movies", title: "The Cellar", genres: []string{"Mystery", "Horror"}},
			themeHalloween, 4},
		{"horror as the third genre", themeSubject{kind: "movies", title: "The Cellar",
			genres: []string{"Comedy", "Mystery", "Horror"}}, themeHalloween, 0},
		{"a keyword for a place that starts with the word", themeSubject{kind: "movies", title: "The Border",
			tags: []themeTag{{"eastern europe", false}}, released: "2001-04-01"}, themeEaster, 0},
		{"a big film of the summer", themeSubject{kind: "movies", title: "Meteor Run", released: "1998-07-01",
			genres: []string{"Action"}, imdbVotes: 300_000}, themeSummer, 4},
		{"a small film of the summer", themeSubject{kind: "movies", title: "Meteor Run", released: "1998-07-01",
			genres: []string{"Action"}, imdbVotes: 9_000}, themeSummer, 0},
		{"a documentary of the summer", themeSubject{kind: "movies", title: "Meteor Run", released: "1998-07-01",
			genres: []string{"Adventure", "Documentary"}, imdbVotes: 300_000}, themeSummer, 0},
		{"a series of the summer", themeSubject{kind: "series", title: "Meteor Run", released: "1998-07-01",
			genres: []string{"Action"}, imdbVotes: 300_000}, themeSummer, 0},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := scoresOf(test.subject)[test.theme]; got != test.score {
				t.Errorf("score = %d, want %d, from %+v", got, test.score, scoreThemes(test.subject))
			}
		})
	}
}

func TestATagThatNamesASubgenreMakesAMember(t *testing.T) {
	cases := []struct {
		name string
		tags []themeTag
		want []string
	}{
		{"a class", []themeTag{{"heist film", true}}, []string{"heists"}},
		{"a keyword, whatever its case", []themeTag{{"Neo-Noir", false}}, []string{"neo-noir"}},
		{"two genres", []themeTag{{"cyberpunk", true}, {"spy", false}}, []string{"cyberpunk", "spies"}},
		{"a keyword that holds the word", []themeTag{{"failed heist", false}}, nil},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			var got []string
			for _, row := range scoreThemes(themeSubject{kind: "movies", title: "The Vault", tags: test.tags}) {
				got = append(got, row.Theme)
			}
			if !slices.Equal(got, test.want) {
				t.Errorf("themes = %v, want %v", got, test.want)
			}
		})
	}
}

// The evidence is what a person reads to learn why a title is in a strip.
func TestAThemeKeepsTheReasonForItsScore(t *testing.T) {
	rows := scoreThemes(themeSubject{library: "house/movies", item: "movie:tmdb:1001", kind: "movies",
		title: "Tower Nine", released: "1988-12-16", tags: []themeTag{{"christmas film", true}},
		dialogue: append(spokenOf(themeChristmas, 9, 5), spokenOf(themeChristmas, 21, 9)...)})

	want := []themePoint{{"class", 4, "christmas film"}, {"dialogue", 4, "21 lines in 9 tenths"},
		{"released", 1, "1988-12-16"}}
	if len(rows) != 1 || rows[0].Name != "Christmas" || !rows[0].Season || rows[0].Score != 9 ||
		!slices.Equal(rows[0].Evidence, want) {
		t.Errorf("rows = %+v, want one Christmas row of 9 points with %+v", rows, want)
	}
}

func TestAPhraseIsFoundOnlyAsAWholeWord(t *testing.T) {
	phrases := map[string]phraseList{}
	for _, season := range seasonThemes {
		phrases[season.theme] = season.phrases
	}
	cases := []struct {
		theme, text, want string
	}{
		{themeChristmas, "Merry CHRISTMAS, everyone.", "CHRISTMAS"},
		{themeChristmas, "It is Christmastime!", "Christmastime"},
		{themeChristmas, "The village of Christmasville", ""},
		{themeChristmas, "An anti-Christmas film", ""},
		{themeChristmas, "Père Noël arrive", "Noël"},
		{themeEaster, "He flew in from Eastern Europe", ""},
		{themeEaster, "Look at the Easter egg hunt", "Easter egg"},
		{themeSummer, "the summer of 1968", ""},
		{themeSummer, "I saw him last summer", ""},
		{themeSummer, "the end of summer", ""},
		{themeSummer, "last summer, and this summer", "summer"},
		{themeSummer, "a job at the summer camp", "summer camp"},
		{themeSummer, "the last summer camp", "summer camp"},
	}
	for _, test := range cases {
		t.Run(test.text, func(t *testing.T) {
			if got, _ := phrases[test.theme].find(test.text); got != test.want {
				t.Errorf("found %q, want %q", got, test.want)
			}
		})
	}
}
