package main

// dialoguetrack.go chooses the track inside a video whose text is the
// dialogue of the video in one language. It reads the markers by the rule that
// media-operator chooses a subtitle track to show with
// (media-screen/src/tracks/subtitle.rs), so the text a person searches is the text the film shows.

import (
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/language"

	"github.com/liken-sh/liken/library-operator/subtitletracks"
)

// The word a commentary track has in its name.
const commentaryWord = "commentary"

// A track with fewer than 1/forcedShare of the lines of the largest track in
// its language counts as forced, even when no flag or name says so.
const forcedShare = 5

// The order the roles are taken in. A commentary has no rank, because it is
// not the dialogue.
const (
	rankFull = iota
	rankHearingImpaired
	rankForced
)

// The track of one language, and false where the video has none that the
// file's index locates: a full track, then one for the hearing impaired, then
// a forced one. The track with more lines wins a tie.
func dialogueTrack(tracks []subtitletracks.Track, tag string) (subtitletracks.Track, bool) {
	var candidates []subtitletracks.Track
	largest := 0
	for _, track := range tracks {
		if canonicalLanguage(track.Language) == tag && track.Cues > 0 && !isCommentary(track) {
			candidates = append(candidates, track)
			largest = max(largest, track.Cues)
		}
	}
	if len(candidates) == 0 {
		return subtitletracks.Track{}, false
	}
	slices.SortStableFunc(candidates, func(a, b subtitletracks.Track) int {
		if order := trackRank(a, largest) - trackRank(b, largest); order != 0 {
			return order
		}
		return b.Cues - a.Cues
	})
	return candidates[0], true
}

func isCommentary(track subtitletracks.Track) bool {
	return track.Commentary || strings.Contains(strings.ToLower(track.Name), commentaryWord)
}

func trackRank(track subtitletracks.Track, largest int) int {
	name := strings.ToLower(track.Name)
	words := strings.FieldsFunc(name, func(r rune) bool { return !unicode.IsLetter(r) })
	switch {
	case track.Forced, strings.Contains(name, "forc"), slices.Contains(words, "signs"),
		track.Cues*forcedShare < largest:
		return rankForced
	case track.HearingImpaired, slices.ContainsFunc(words, func(word string) bool {
		return word == fileRoleSDH || word == "cc" || word == hearingImpairedTag
	}):
		return rankHearingImpaired
	}
	return rankFull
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
