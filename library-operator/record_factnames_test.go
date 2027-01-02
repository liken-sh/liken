package main

// What this test proves: the answers in programs/testdata/facts/names.json
// are those of this program. They are how the facts compare the title of a
// folder with a provider's, read the title of an episode from a file name,
// name a person's folder, and make one line of a keyword. RECORD=1 writes them.

import "testing"

// Titles, people, and keywords as providers and tools write them, beside the
// names of files and folders that the catalog's recorded answers have.
var recordedTitles = []string{
	"Pine Hollow (US)", "Pine Hollow (us)", "Pine Hollow (1990)", "(US)", "(US) Pine Hollow", "Pine (Hollow) (US)", "Pine Hollow (US",
	"Pine Hollow ()", "Pine Hollow ( US )", " Pine Hollow ", "Pine Hollow)", "((", "))", "( )", "a (é)",
	"Harbor II", "Harbor ii", "Harbor XIII", "Harbor XIV", "Harbor I", "II", "The II", "X", "The X", "Rocky IV: Part V", "Vi", "Civic",
	"The The", "A A", "The", "An", "The A Team", "The A-Team", "And the Band", "Don't Look", "Don’t Look", "Half–Light", "Half—Light",
	"Mr. & Mrs. Vance", "Vance & Daughters", "50/50", "1+1", "½", "²", "№ 5", "Ⅳ", "ⅳ", "Œdipe", "Æon", "Straße", "STRASSE", "ŒÆ", "Þór", "Ðal",
	"Oren Tally", "Oren  Tally", "O.", "O'Tally", "Ó Tally", "李 小龍", "А. Б.", "-", "--a--", "J", "J K", "É", "é.", "Renée-Zoé d'Or", "3", "X Æ A-12",
	"small\ttown", "small\u0000town", "small\u000btown", "\u0085town\u0085", "\ufffetown\uffff", "two\u2028lines", "a\u00a0b", "a\u3000b", "\ufefftown", "a\u001cb",
}

var recordedEpisodeFiles = []string{
	"Pine Hollow - S01E02 - The Long Night.mkv", "Pine Hollow - s01e02 - The Long Night [1080p].mkv", "Pine Hollow S01E02 The Long Night (1080p).mkv",
	"Pine Hollow - S01E02 - The Long Night [WEB] [1080p] (GRP).mkv", "Pine Hollow - S01E02 - Part (1).mkv", "Pine Hollow - S01E02 - Part (1) [x].mkv",
	"S01E02.mkv", "S01E02 -.mkv", "S01E02 - .mkv", "S01E02 [1080p].mkv", "S01E02 - [The Night].mkv", "S01E02.The.Long.Night.1080p.mkv", "S01E02_The_Night.mkv",
	"S01E02-E03 - Two Nights.mkv", "S01E02-03 - Two Nights.mkv", "S01E02 - One - Two.mkv", "S01E02 - One -Two.mkv", "1x02 - The Night.mkv",
	"S01E02 - Nuit (é).mkv", "S01E02 - Nuit ].mkv", "S01E02 - Nuit [a]b].mkv", "S01E02 - Nuit [a [b].mkv", "S01E02 - Nuit  (a) .mkv", "S01E02 - Nuit\t(a).mkv",
	"S01E02 - Nuit\u00a0(a).mkv", "S01E02 - Nuit\u000b(a).mkv", "S01E02 - Nuit\n(a\nb).mkv", "S01E02 - (a)(b).mkv", "S01E02 - Nuit ((a)).mkv", "S01E02 - Nuit [a)].mkv", "S01E02 - Nuit (a].mkv", "S00E01 - Special.mkv", "No mark.mkv", "S01E02 - A.B",
}

func TestTheRecordedFactNamesAreCurrent(t *testing.T) {
	type title struct {
		Text      string `json:"text"`
		Plain     string `json:"plain"`
		Title     string `json:"title"`
		Qualifier string `json:"qualifier"`
		Year      int    `json:"year"`
		Country   string `json:"country"`
		Folder    string `json:"folder"`
		FolderID  string `json:"folderWithAnId"`
		OneLine   string `json:"oneLine"`
	}
	type file struct {
		Name    string `json:"name"`
		Season  int    `json:"season"`
		Episode int    `json:"episode"`
		Title   string `json:"title"`
	}
	answers := struct {
		Titles []title `json:"titles"`
		Files  []file  `json:"files"`
	}{}
	for _, text := range append(append([]string{}, recordedNames...), recordedTitles...) {
		base, qualifier := partTitle(text)
		answers.Titles = append(answers.Titles, title{
			Text: text, Plain: normalizeTitle(text), Title: base, Qualifier: qualifier,
			Year: qualifiedYear(qualifier), Country: countryCode(qualifier),
			Folder:   contributorDirectory(contributorSlug(text, nil)),
			FolderID: contributorDirectory(contributorSlug(text, providerIDs{"imdb": "nm9000031", "tmdb": "9031"})),
			OneLine:  oneLineText(text),
		})
	}
	for _, name := range append(append([]string{}, recordedNames...), recordedEpisodeFiles...) {
		clue, _ := episodeClueFrom(name)
		answers.Files = append(answers.Files, file{Name: name, Season: clue.season, Episode: clue.episode, Title: clue.title})
	}
	keepRecorded(t, "facts/names.json", answers)
}
