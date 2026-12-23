package main

import (
	"testing"

	"github.com/liken-sh/liken/library-operator/subtitletracks"
)

func TestTheTrackThatIsTheDialogueOfAVideo(t *testing.T) {
	track := func(name string, cues int) subtitletracks.Track {
		return subtitletracks.Track{Language: "eng", Name: name, Cues: cues}
	}
	forced := track("the flagged one", 900)
	forced.Forced = true
	impaired := track("", 1200)
	impaired.HearingImpaired = true
	commentary := track("the flagged one", 2000)
	commentary.Commentary = true
	french := track("Complet", 900)
	french.Language = "fre"
	unnamed := track("no language", 900)
	unnamed.Language = "und"

	tests := []struct {
		name     string
		tracks   []subtitletracks.Track
		language string
		want     string
		held     bool
	}{
		{name: "no track", language: "en"},
		{name: "a track of another language", tracks: []subtitletracks.Track{french}, language: "en"},
		{name: "a full track before the one with sounds", language: "en", held: true, want: "Full",
			tracks: []subtitletracks.Track{track("English SDH", 1300), track("Full", 1000)}},
		{name: "a full track before the flagged one with sounds", language: "en", held: true, want: "Full",
			tracks: []subtitletracks.Track{impaired, track("Full", 1000)}},
		{name: "the track with sounds before a forced one", language: "en", held: true, want: "CC",
			tracks: []subtitletracks.Track{forced, track("CC", 1000)}},
		{name: "a forced track where there is no other", language: "en", held: true, want: "Forced",
			tracks: []subtitletracks.Track{track("Forced", 12)}},
		{name: "a short track with no mark is a forced one", language: "en", held: true, want: "SDH",
			tracks: []subtitletracks.Track{track("English", 30), track("SDH", 1000)}},
		{name: "never a commentary", language: "en",
			tracks: []subtitletracks.Track{commentary, track("Director's Commentary", 2000)}},
		{name: "the longer of two full tracks", language: "en", held: true, want: "long",
			tracks: []subtitletracks.Track{track("short", 900), track("long", 1000)}},
		{name: "a track that the index does not locate", language: "en",
			tracks: []subtitletracks.Track{track("English", 0)}},
		{name: "a track with no language", language: "", held: true, want: "no language",
			tracks: []subtitletracks.Track{french, unnamed}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, held := dialogueTrack(test.tracks, test.language)

			if held != test.held || got.Name != test.want {
				t.Errorf("chose %q (%v), want %q (%v)", got.Name, held, test.want, test.held)
			}
		})
	}
}

func TestOneLanguageHasOneSpelling(t *testing.T) {
	tests := map[string]string{
		"en": "en", "eng": "en", "en-US": "en", "fre": "fr", "fra": "fr", "pt-BR": "pt", "zh-Hans": "zh",
		"chi": "zh", "fil": "fil", "und": "", "": "", "not a language": "",
	}
	for tag, want := range tests {
		t.Run(tag, func(t *testing.T) {
			if got := canonicalLanguage(tag); got != want {
				t.Errorf("canonicalLanguage(%q) = %q, want %q", tag, got, want)
			}
		})
	}
}
