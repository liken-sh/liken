package main

// themelength.go scores how long a film runs (plan 115).

import "fmt"

// shortEnough answers whether a film runs for at most maxMinutes.
//
// Its length is the longer of the running time that the .nfo file states and
// the longest video. A file that is cut short, or that holds a bonus feature in
// place of the film, would make a feature film a short, and a stated time that
// is wrong would too. A film with neither length is not known to be short.
//
// The seconds of the last minute don't count, because a stated time has none
// and the media browser shows none. So a film of 40 minutes and 20 seconds
// that its .nfo file states as 40 is a film of 40 minutes by both lengths.
func shortEnough(subject themeSubject, maxMinutes int) (themePoint, bool) {
	seconds := max(subject.stated, subject.measured)
	minutes := seconds / 60
	if subject.kind != "movies" || seconds <= 0 || minutes > int64(maxMinutes) {
		return themePoint{}, false
	}
	return themePoint{"length", themeThreshold, fmt.Sprintf("%d min", minutes)}, true
}

// longestVideos answers the length in seconds of the longest main video of
// each item. A trailer and an extra are not the film. A file that was replaced
// has no length until the probe reads the new one.
func (r *walkResult) longestVideos() map[string]int64 {
	longest := map[string]int64{}
	for _, video := range filesOfType(r.files, fileTypeVideo) {
		if video.Role != fileRolePrimary {
			continue
		}
		for _, link := range video.Items {
			longest[link.Item] = max(longest[link.Item], video.DurationMs/1000)
		}
	}
	return longest
}
