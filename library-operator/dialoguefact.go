package main

// dialoguefact.go is the dialogue fact: the words spoken in a video, as a text
// file that a screen can search (plan 111). A video with a subtitle file
// beside it has its text already, and the fact only reads that file. For any
// other, the fact reads a text subtitle track out of the video and writes it
// under .liken/dialogue/. It asks no provider and decodes nothing.
// The program finds each line through the index in the file, so one film costs
// a thousand or two small reads and not a read of the film.
//
// The ledger has one entry for each text, a subtitle file beside the video as
// well as an extracted one, so what the fact learns from the words has one
// place and the walk opens no text.

import (
	"slices"
	"strings"

	"golang.org/x/text/language"
)

// The languages the fact looks for, which every container that reads a folder
// takes. The walk compares them with the ones a ledger answers for.
const libraryDialogueLanguagesVariable = "LIBRARY_DIALOGUE_LANGUAGES"

// The languages the operator asks the fact for: the ones the household reads
// subtitles in, and where it states none, the library's.
func dialogueLanguages(subtitles, library []string) []string {
	var languages []string
	for _, list := range [][]string{subtitles, library} {
		for _, tag := range list {
			if tag = canonicalLanguage(tag); tag != "" && !slices.Contains(languages, tag) {
				languages = append(languages, tag)
			}
		}
		if len(languages) > 0 {
			return languages
		}
	}
	return []string{defaultLanguage}
}

func dialogueLanguagesEnv(library *Library, plan libraryJob, languages []string) []EnvVar {
	if !libraryRunsFact(library, factDialogue) {
		return nil
	}
	return []EnvVar{{Name: libraryDialogueLanguagesVariable,
		Value: strings.Join(dialogueLanguages(plan.subtitleLanguages, libraryLanguages(library, languages)), ",")}}
}

// The base language of a tag in its shortest code, so that en, eng, and en-US
// are all en. A subtitle file's name and a container spell one language in two
// ways, and the dialogue table holds one row for each language. It is empty
// for und, and for a word that is no language code.
func canonicalLanguage(tag string) string {
	parsed, err := language.Parse(tag)
	if err != nil {
		return ""
	}
	base, confidence := parsed.Base()
	if confidence != language.Exact {
		return ""
	}
	return base.String()
}
