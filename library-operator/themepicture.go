package main

// themepicture.go scores what the pictures of a film show (plan 112).

import (
	"fmt"
	"slices"
)

const (
	// The fewest lit pictures that say anything of a film: five minutes of it.
	fewestPictures = 30
	// The share of a film's pictures with no color that makes it a black and
	// white film. In a test library of 1,600 films each black and white film had
	// 88% or more, and each color film 71% or less.
	blackAndWhitePercent = 80
	// A film shorter than an hour is no choice for an evening.
	featureSeconds = 60 * 60
)

// What the tiles of one video of a film show.
type pictureEvidence struct {
	pictures  int
	colorless int
	seconds   int64
}

// blackAndWhite answers whether a film is one in black and white. A film with a color version beside it is still one,
// because a person can play the version in black and white. A documentary is
// not, because the film in it is often from an archive.
func blackAndWhite(subject themeSubject) (themePoint, bool) {
	// An .nfo file can lack the running time, so the longest video gives it too.
	seconds := subject.seconds
	for _, video := range subject.pictures {
		seconds = max(seconds, video.seconds)
	}
	if seconds < featureSeconds || slices.Contains(subject.genres, "Documentary") {
		return themePoint{}, false
	}
	for _, video := range subject.pictures {
		if video.pictures < fewestPictures {
			continue
		}
		if percent := 100 * video.colorless / video.pictures; percent >= blackAndWhitePercent {
			return themePoint{"picture", themeThreshold, fmt.Sprintf("%d%% of the pictures have no color", percent)}, true
		}
	}
	return themePoint{}, false
}
