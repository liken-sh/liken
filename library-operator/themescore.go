package main

// themescore.go decides which themes a title belongs to. Each signal gives
// points, and a title is a member at themeThreshold. No one weak signal makes
// a member: a plot that mentions Christmas gives 2, so a film also needs its
// dialogue, its keywords, or its release date to agree. The function reads
// nothing but what it is given, so every answer can be repeated in a test.

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// The points a title needs to be a member of a theme.
const themeThreshold = 4

// How many votes on IMDb a summer release has before the votes count as a
// signal that it was a big one.
const summerVotes = 250_000

// What the score of one movie, series, or episode reads.
type themeSubject struct {
	library string
	item    string
	// The table that holds the item: movies, series, or episodes.
	kind      string
	title     string
	plot      string
	tagline   string
	released  string
	genres    []string
	tags      []themeTag
	imdbVotes int
	// The count of each subtitle file of the item. The best one is used.
	dialogue []dialogueEvidence
	// The running time of a film, and what the tiles of each of its videos show.
	seconds  int64
	pictures []pictureEvidence
}

// One tag of the title. Class says that Wikidata puts the title in the class
// the tag names, which is a stronger statement than a keyword.
type themeTag struct {
	name  string
	class bool
}

// scoreThemes answers the themes the title is a member of, the calendar's
// first, in the vocabulary's order.
func scoreThemes(subject themeSubject) []themeRow {
	var rows []themeRow
	for _, season := range seasonThemes {
		points := season.points(subject)
		if score := pointsOf(points); score >= themeThreshold {
			rows = append(rows, themeRow{Library: subject.library, Item: subject.item, Kind: subject.kind,
				Theme: season.theme, Name: season.name, Season: true, Score: score, Evidence: points})
		}
	}
	for _, subgenre := range subgenreThemes {
		if point, member := subgenre.point(subject); member {
			rows = append(rows, themeRow{Library: subject.library, Item: subject.item, Kind: subject.kind,
				Theme: subgenre.theme, Name: subgenre.name, Score: point.Points, Evidence: []themePoint{point}})
		}
	}
	if point, member := blackAndWhite(subject); member {
		rows = append(rows, themeRow{Library: subject.library, Item: subject.item, Kind: subject.kind,
			Theme: blackAndWhiteTheme.theme, Name: blackAndWhiteTheme.name, Score: point.Points, Evidence: []themePoint{point}})
	}
	return rows
}

func pointsOf(points []themePoint) int {
	score := 0
	for _, point := range points {
		score += point.Points
	}
	return score
}

func (s seasonTheme) points(subject themeSubject) []themePoint {
	if s.theme == themeSummer {
		return s.summerPoints(subject)
	}
	points := s.textPoints(subject)
	if found, held := s.phrases.find(subject.title); held {
		points = append([]themePoint{{"title", 4, found}}, points...)
	}
	// The date says nothing alone: most of what a December releases has nothing
	// to do with Christmas. An episode's air date says more than a film's
	// release, because a series airs its Christmas episode at Christmas.
	if len(points) > 0 && s.releasedInSeason(subject.released) {
		weight := 1
		if subject.kind == "episodes" {
			weight = 2
		}
		points = append(points, themePoint{"released", weight, subject.released})
	}
	if s.theme == themeHalloween && slices.Contains(mainGenres(subject), "Horror") {
		points = append(points, themePoint{"genre", 4, "Horror"})
	}
	return points
}

// The signals that every theme of the calendar reads: a class and a keyword,
// the plot, the tagline, and the dialogue.
func (s seasonTheme) textPoints(subject themeSubject) []themePoint {
	var points []themePoint
	var class, keyword, object string
	for _, tag := range subject.tags {
		switch {
		case s.objects != nil && s.objects.MatchString(tag.name):
			object = cmp.Or(object, tag.name)
		case !s.keywords.MatchString(tag.name):
		case tag.class:
			class = cmp.Or(class, tag.name)
		default:
			keyword = cmp.Or(keyword, tag.name)
		}
	}
	if class != "" {
		points = append(points, themePoint{"class", 4, class})
	}
	if keyword != "" {
		points = append(points, themePoint{"keyword", 3, keyword})
	} else if object != "" {
		points = append(points, themePoint{"keyword", 1, object})
	}
	if found, held := s.phrases.find(subject.plot); held {
		points = append(points, themePoint{"plot", 2, found})
	}
	if found, held := s.phrases.find(subject.tagline); held {
		points = append(points, themePoint{"tagline", 2, found})
	}
	if spread := bestSpread(subject.dialogue, s.theme); spread.points() > 0 {
		points = append(points, themePoint{"dialogue", spread.points(),
			fmt.Sprintf("%d lines in %d tenths", spread.Lines, spread.Tenths)})
	}
	return points
}

// Summer has no holiday to name, so its first evidence is the release: a film
// of the season's kind that came out in the season. It is a theme of films
// alone, and a documentary is not a blockbuster.
func (s seasonTheme) summerPoints(subject themeSubject) []themePoint {
	if subject.kind != "movies" || slices.Contains(subject.genres, "Documentary") {
		return nil
	}
	var points []themePoint
	if s.releasedInSeason(subject.released) {
		points = append(points, themePoint{"released", 2, subject.released})
	}
	for _, genre := range mainGenres(subject) {
		if genre == "Action" || genre == "Adventure" || genre == "Science Fiction" {
			points = append(points, themePoint{"genre", 1, genre})
			break
		}
	}
	if subject.imdbVotes >= summerVotes {
		points = append(points, themePoint{"votes", 1, strconv.Itoa(subject.imdbVotes)})
	}
	for _, point := range s.textPoints(subject) {
		if point.Signal != "tagline" {
			points = append(points, point)
		}
	}
	return points
}

// A title's first two genres say what it is, and a later one what it touches.
// An episode has no genres of its own.
func mainGenres(subject themeSubject) []string {
	return subject.genres[:min(2, len(subject.genres))]
}

// Whether a full release date is inside the theme's dates, both included. A
// range whose end is before its start crosses the new year.
func (s seasonTheme) releasedInSeason(released string) bool {
	if len(released) < len("2006-01-02") {
		return false
	}
	day := released[len("2006-"):len("2006-01-02")]
	if s.from <= s.to {
		return s.from <= day && day <= s.to
	}
	return day >= s.from || day <= s.to
}

// A subgenre is a statement about the whole title, so its one signal is a tag
// that names the genre itself.
func (s subgenreTheme) point(subject themeSubject) (themePoint, bool) {
	point, member := themePoint{}, false
	for _, tag := range subject.tags {
		if !slices.Contains(s.tags, strings.ToLower(tag.name)) {
			continue
		}
		if tag.class {
			return themePoint{"class", themeThreshold, tag.name}, true
		}
		if !member {
			point, member = themePoint{"keyword", themeThreshold, tag.name}, true
		}
	}
	return point, member
}
