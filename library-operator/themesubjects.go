package main

// themesubjects.go gathers what the theme score reads. The scan of a title
// folder leaves one subject per movie, series, and episode, with what the
// .nfo file holds. The rest is in ledgers that the folder read opens later,
// so the score runs once at the end of the folder read, when all of it is
// known.

import (
	"slices"
	"strings"
)

func (m movieMeta) themeSubject(library, item, title string) themeSubject {
	return themeSubject{library: library, item: item, kind: "movies", title: title, released: m.Released,
		plot: m.Body.Plot, tagline: m.Body.Tagline, genres: m.Body.Genres, tags: plainTags(m.Tags), imdbVotes: m.IMDbVotes,
		seconds: m.Duration, stated: m.Stated}
}

func (m seriesMeta) themeSubject(library, item, title string) themeSubject {
	return themeSubject{library: library, item: item, kind: "series", title: title, released: m.Released,
		plot: m.Body.Plot, tagline: m.Body.Tagline, genres: m.Body.Genres, tags: plainTags(m.Tags), imdbVotes: m.IMDbVotes}
}

// An episode has no tags and no genres of its own.
func (m episodeMeta) themeSubject(library, item, title string) themeSubject {
	return themeSubject{library: library, item: item, kind: "episodes", title: title, released: m.Released,
		plot: m.Body.Plot}
}

func plainTags(names []string) []themeTag {
	tags := make([]themeTag, 0, len(names))
	for _, name := range names {
		if name = strings.TrimSpace(name); name != "" {
			tags = append(tags, themeTag{name: name})
		}
	}
	return tags
}

// The number of votes the .nfo file gives for the IMDb rating.
func imdbVotes(ratings []nfoRating) int {
	if rating := ratingNamed(ratings, imdbRatingName); rating != nil {
		return rating.Votes
	}
	return 0
}

// scoreThemes turns the subjects into rows and drops them. It runs before
// fillRatings, which drops the rating ledgers that this reads. It runs after
// fillTaglines, which gives a subject the tagline its .nfo file lost, and after
// fillDialogue, which gives each subject the counts of its subtitle files. The
// dialogue fact made those counts and its ledger holds them, because a library
// has thousands of subtitle files and the walk would read all of them over the
// network.
func (r *walkResult) scoreThemes(subgenres []CatalogSubgenre) {
	for _, kept := range r.keptRatings {
		if kept.fact != factRatingIMDb || kept.entry.Rating == nil {
			continue
		}
		for at := range r.themeSubjects {
			if subject := &r.themeSubjects[at]; subject.item == kept.item && subject.imdbVotes == 0 {
				subject.imdbVotes = kept.entry.Rating.Votes
			}
		}
	}
	longest := r.longestVideos()
	for _, subject := range r.themeSubjects {
		subject.tags = withLedgerTags(subject.tags, r.keywords[subject.item])
		subject.pictures = r.pictures[subject.item]
		subject.measured = longest[subject.item]
		r.themes = append(r.themes, scoreThemes(subject, subgenres)...)
	}
	r.themeSubjects, r.keywords, r.pictures = nil, nil, nil
}

// withLedgerTags adds what the keywords ledger knows. The classes of Wikidata
// come from the ledger alone, whatever tags the .nfo file has: a media server
// that saves its own metadata can drop any of them, and the title is still in
// the class. A keyword of TMDb's counts where the file has the tag, or where
// such a program dropped all of them.
func withLedgerTags(tags []themeTag, entries []keywordEntry) []themeTag {
	names := tagNames(tags)
	for _, entry := range entries {
		switch {
		case entry.isClass():
			tags = slices.DeleteFunc(tags, func(tag themeTag) bool { return strings.EqualFold(tag.name, entry.Name) })
			tags = append(tags, themeTag{name: entry.Name, class: true})
		case !entry.Removed && !hasTag(names, entry.Name) && keywordsRewritten(names, entries, entry):
			tags = append(tags, themeTag{name: entry.Name})
		}
	}
	return tags
}

func tagNames(tags []themeTag) []string {
	names := make([]string, len(tags))
	for at, tag := range tags {
		names[at] = tag.name
	}
	return names
}
