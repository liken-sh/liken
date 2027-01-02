package main

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/liken-sh/liken/library-operator/subtitletracks"
	"github.com/liken-sh/liken/library-operator/subtitletracks/subtitletrackstest"
)

type recordedTrack struct {
	Language   string `json:"language"`
	Name       string `json:"name"`
	Forced     bool   `json:"forced"`
	Impaired   bool   `json:"impaired"`
	Commentary bool   `json:"commentary"`
	Cues       int    `json:"cues"`
}

type recordedChoice struct {
	Tracks   []recordedTrack `json:"tracks"`
	Language string          `json:"language"`
	Chosen   int             `json:"chosen"`
}

func TestTheRecordedTrackChoicesAreCurrent(t *testing.T) {
	random := recordedRandom("choices")
	names := []string{"", "", "", "English", "Full", "Forced", "FORCÉ", "English (forced)", "Signs & Songs", "Designs", "SDH", "English SDH",
		"[CC]", "Accent", "HI", "Hindi", "Director's Commentary", "COMMENTARY", "hi-fi", "Ünsigns", "signs2", "sdh_2"}
	languages := []string{"", "eng", "eng", "en", "en-US", "fre", "fra", "fr-CA", "und", "not a language"}
	cues := []int{0, 1, 2, 3, 9, 10, 11, 49, 50, 51, 900, 1200}
	var cases []recordedChoice
	for range generatedCases(120) {
		one := recordedChoice{Language: oneOf(random, "en", "en", "fr", ""), Chosen: -1, Tracks: []recordedTrack{}}
		var tracks []subtitletracks.Track
		for range random.IntN(6) {
			track := recordedTrack{Language: oneOf(random, languages...), Name: oneOf(random, names...), Forced: random.IntN(8) == 0,
				Impaired: random.IntN(8) == 0, Commentary: random.IntN(10) == 0, Cues: oneOf(random, cues...)}
			one.Tracks = append(one.Tracks, track)
			tracks = append(tracks, subtitletracks.Track{Language: track.Language, Name: track.Name, Forced: track.Forced,
				HearingImpaired: track.Impaired, Commentary: track.Commentary, Cues: track.Cues})
		}
		if chosen, held := dialogueTrack(tracks, one.Language); held {
			one.Chosen = slices.IndexFunc(tracks, func(track subtitletracks.Track) bool { return sameTrack(track, chosen) })
		}
		cases = append(cases, one)
	}
	keepCases(t, "dialogue/choices.jsonl", cases)
}

// Two tracks that are the same in every way have the same text in a choice,
// and the first of them is the one.
func sameTrack(a, b subtitletracks.Track) bool {
	return a.Language == b.Language && a.Name == b.Name && a.Forced == b.Forced && a.HearingImpaired == b.HearingImpaired &&
		a.Commentary == b.Commentary && a.Cues == b.Cues
}

type recordedAnswer struct {
	// The ledger as the read began, and as it is at the end of the read, when
	// another cluster has changed it.
	Before string `json:"before"`
	Now    string `json:"now"`
	// A ledger with the texts of the answer.
	Texts  string   `json:"texts"`
	Asked  []string `json:"asked"`
	Unread []string `json:"unread"`
	Missed string   `json:"missed"`
	Failed string   `json:"failed"`
	Slow   bool     `json:"slow"`

	Ledger  string   `json:"ledger"`
	Dropped []string `json:"dropped"`
}

func ledgerText(t *testing.T, ledger likenLedger) string {
	t.Helper()
	data, err := yaml.Marshal(ledger)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestTheRecordedDialogueAnswersAreCurrent(t *testing.T) {
	random := recordedRandom("answers of the dialogue")
	// 2027-01-02T03:04:05Z
	began := time.Unix(1_798_859_045, 0).UTC()
	entry := func(path string, language string) dialogueEntry {
		held := dialogueEntry{Path: path, Language: language, Modified: 5, Lines: random.IntN(3), At: began.Add(-time.Duration(1+random.IntN(3)) * time.Hour),
			Source: dialogueFromTrack, Text: ".liken/dialogue/" + dialogueFileName(path, language)}
		if random.IntN(3) == 0 {
			held.Source, held.Text = dialogueFromSidecar, path+"."+language+".srt"
		}
		return held
	}
	languages := []string{"", "en", "fr", "es"}
	entries := func(path string) []dialogueEntry {
		var list []dialogueEntry
		for _, language := range languages {
			if random.IntN(2) == 0 {
				list = append(list, entry(path, language))
			}
		}
		return list
	}
	some := func() []string {
		return slices.DeleteFunc(slices.Clone(languages[1:]), func(string) bool { return random.IntN(2) == 0 })
	}
	reasons := []string{"", dialogueTooSlow, dialogueUnfinished}
	var cases []recordedAnswer
	for range generatedCases(25) {
		before := likenLedger{Dialogue: append(entries("film.mkv"), entries("other.mkv")...)}
		video := spokenVideo{entry: "film.mkv", started: likenAttempt{At: began}}
		for _, held := range before.Dialogue {
			if held.Path == video.entry {
				video.held = append(video.held, held)
			}
		}
		if random.IntN(3) > 0 {
			video.last = likenAttempt{Path: video.entry, At: began.Add(-time.Hour), Result: attemptError, Reason: oneOf(random, reasons...), Languages: some()}
			before.noteAttempt(video.last)
		}
		now := likenLedger{Dialogue: slices.Clone(before.Dialogue), Attempts: []likenAttempt{{Path: "other.mkv", At: began, Result: attemptFound}}}
		if random.IntN(2) == 0 {
			now.Dialogue = append(now.Dialogue, entry(video.entry, "es"))
		}
		answer := dialogueAnswer{asked: some(), texts: entries(video.entry)}
		if len(answer.asked) == 0 {
			answer.asked = []string{"en"}
		}
		answer.unread = slices.DeleteFunc(slices.Clone(answer.asked), func(string) bool { return random.IntN(2) == 0 })
		one := recordedAnswer{Before: ledgerText(t, before), Now: ledgerText(t, now), Texts: ledgerText(t, likenLedger{Dialogue: answer.texts}),
			Asked: answer.asked, Unread: answer.unread, Dropped: []string{}}
		if random.IntN(2) == 0 {
			one.Missed = "no text track in en"
			answer.missed = errors.New(one.Missed)
		}
		var failed error
		switch random.IntN(4) {
		case 0:
			one.Failed = "the server went away"
			failed = errors.New(one.Failed)
		case 1:
			one.Slow = true
			failed = context.DeadlineExceeded
		}
		attempt := answer.attempt(video, failed)
		one.Dropped = append(one.Dropped, now.noteDialogue(video, answer.texts, failed == nil)...)
		now.noteAttempt(attempt)
		one.Ledger = ledgerText(t, now)
		cases = append(cases, one)
	}
	keepCases(t, "dialogue/ledgers.jsonl", cases)
}

// The videos of the tests of the fact: one with a track in English and one
// in Spanish, and one whose track names no language.
func TestTheVideosOfTheDialogueTestsAreCurrent(t *testing.T) {
	spanish := englishTrack("La marea baja.")
	spanish.Language = "spa"
	unnamed := englishTrack("The tide is out.")
	unnamed.Language = "und"
	for name, tracks := range map[string][]subtitletrackstest.Track{
		"named.mkv":   {englishTrack("The tide is out.", "Then we walk."), spanish},
		"unnamed.mkv": {unnamed},
	} {
		keepFile(t, "dialogue/"+name, subtitletrackstest.Matroska{Tracks: tracks}.Bytes())
	}
}
