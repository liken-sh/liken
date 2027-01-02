package main

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// The readers of a subtitle file: its cues, the quiet stretches, the two
// hints that they give, and the lines that speak of a season.
func TestTheRecordedSubtitleFilesAreCurrent(t *testing.T) {
	type cue struct {
		Start  int64  `json:"start"`
		End    int64  `json:"end"`
		Words  string `json:"words"`
		Spoken bool   `json:"spoken"`
	}
	type spread struct {
		Lines  int `json:"lines"`
		Tenths int `json:"tenths"`
	}
	type answer struct {
		Name     string            `json:"name"`
		Data     []byte            `json:"data"`
		Duration int64             `json:"duration"`
		Cues     []cue             `json:"cues"`
		Dialogue string            `json:"dialogue"`
		Credits  *int64            `json:"credits"`
		Intro    *timeSpan         `json:"intro"`
		Themes   map[string]spread `json:"themes"`
	}
	random := recordedRandom("subtitles")
	var answers []answer
	for at := range generatedCases(50) {
		name := oneOf(random, "a.srt", "a.srt", "a.VTT", "a.ass", "b.ssa")
		data := randomSubtitles(random, name)
		if at%3 == 2 {
			data = damaged(random, data)
		}
		if strings.Contains(strings.ToLower(string(data)), "inf") || strings.Contains(strings.ToLower(string(data)), "nan") {
			continue
		}
		made := answer{Name: name, Data: data, Cues: []cue{}, Duration: int64(random.IntN(7_200_000)), Themes: map[string]spread{}}
		cues := readSubtitleCues(name, data)
		// A time such as 1e28 has no place in a number of milliseconds, and the
		// other program has no cue there.
		if slices.ContainsFunc(cues, func(one subtitleCue) bool { return min(one.span.Start, one.span.End) < 0 }) {
			continue
		}
		for _, one := range cues {
			made.Cues = append(made.Cues, cue{Start: one.span.Start, End: one.span.End, Words: one.words, Spoken: one.spoken})
		}
		if dialogue, held := dialogueOf(spokenCues(cues)); held {
			made.Dialogue = dialogue.column()
			made.Duration = max(0, dialogue.Last+int64(random.IntN(400_000))-100_000)
			if start, held := dialogue.creditsStart(made.Duration); held {
				made.Credits = &start
			}
			if span, held := dialogue.introSpan(made.Duration); held {
				made.Intro = &span
			}
		}
		for theme, counted := range countDialogue(cues).Themes {
			made.Themes[theme] = spread(counted)
		}
		answers = append(answers, made)
	}
	keepCases(t, "subtitles/files.jsonl", answers)
}

var subtitleWords = []string{
	"The tide is out.", "<i>Who goes there?</i>", "{\\an8}Merry Christmas!", "♪ la la ♪", "#", "", "  ", "It's Halloween\\Nnight", "a > b < c",
	"See you last summer", "the summer of 1968", "Summer vacation starts", "the summer of ’68", "summer, and summer of '70s", "Feliz Navidad",
	"クリスマス", "С Рождеством!", "trick-or-treat", "Happy New Year's", "O'Easter", "easter eggs", "Valentines day", "valentine's day", "Santa’s", "x-mas",
	"\u00a0nothing\u2003", "K\u212a", "ſummer", "Independence--> day", "1, 2, 3, 4", "last  summer", "lasT SUMMERTIME", "blast summer", "é last summer",
}

func randomSubtitles(random *rand.Rand, name string) []byte {
	var out strings.Builder
	ending := oneOf(random, "\n", "\n", "\r\n", "\r\r\n")
	now := int64(random.IntN(200_000))
	substation := strings.HasSuffix(name, "s") && name != "a.VTTs" || strings.HasSuffix(name, ".ssa")
	stamp := func(at int64) string {
		hours, minutes, seconds, rest := at/3_600_000, at/60_000%60, at/1000%60, at%1000
		switch random.IntN(12) {
		case 0:
			return fmt.Sprintf("%02d:%02d.%03d", minutes, seconds, rest)
		case 1:
			return fmt.Sprintf("%d:%02d:%02d.%02d", hours, minutes, seconds, rest/10)
		case 2:
			return oneOf(random, "", "1:2:3:4", "00:-1:02", "+1:+2:+3.5", "00:00:1e2", "00:00:.5", "00:00:5.", "00:00:0.0005", "x:00:01", "00:00:-0", "00:0 0:01", "00:00:01.99949999")
		}
		return fmt.Sprintf("%02d:%02d:%02d,%03d", hours, minutes, seconds, rest)
	}
	if random.IntN(4) == 0 {
		out.WriteString("WEBVTT" + ending + ending)
	}
	for at := range 2 + random.IntN(12) {
		now += int64(oneOf(random, 500, 3000, 31_000, 50_000, 119_000, 125_000, -2000))
		until := now + int64(random.IntN(6000))
		words := oneOf(random, subtitleWords...)
		if random.IntN(3) == 0 {
			words += oneOf(random, " ", ending, ", ") + oneOf(random, subtitleWords...)
		}
		if substation {
			fmt.Fprintf(&out, "%sDialogue: 0,%s,%s,Default,,0,0,0,,%s%s", oneOf(random, "", "", " ", "x"), stamp(max(0, now)), stamp(max(0, until)), words, ending)
			continue
		}
		fmt.Fprintf(&out, "%d%s%s --> %s%s%s%s%s", at+1, ending, stamp(max(0, now)), stamp(max(0, until)), oneOf(random, "", "", " position:50%"), ending, words, ending)
		if random.IntN(10) > 0 {
			out.WriteString(ending)
		}
	}
	return []byte(out.String())
}

// What the catalog's column of a dialogue holds, and how it is read again.
func TestTheRecordedDialogueColumnsAreCurrent(t *testing.T) {
	type answer struct {
		Column string `json:"column"`
		Again  string `json:"again"`
		Held   bool   `json:"held"`
	}
	var answers []answer
	for _, column := range []string{
		"", "{}", "x", `{"first":1,"last":2}`, `{"first":1,"last":2,"gaps":[{"start":3,"end":4}]}`, `{"first":"1"}`, `{"first":1.5}`,
		`{"first":1,"more":{"a":[1]}}`, `{"first":1} x`, `{"gaps":[{}]}`, `{"first":9223372036854775807}`, `{"first":9223372036854775808}`, "  {\"first\":1}\n",
	} {
		made := answer{Column: column}
		if dialogue := dialogueColumn(column); dialogue != nil {
			made.Held, made.Again = true, dialogue.column()
		}
		answers = append(answers, made)
	}
	keepCases(t, "subtitles/columns.jsonl", answers)
}

// The first phrase of a season that a text has, which the score of a title
// reads, and whether a keyword is one of the season or of an object of it.
func TestTheRecordedPhrasesAreCurrent(t *testing.T) {
	type answer struct {
		Text     string   `json:"text"`
		Phrases  []string `json:"phrases"`
		Keywords []string `json:"keywords"`
		Objects  []string `json:"objects"`
	}
	random := recordedRandom("phrases")
	texts := append([]string{
		"christmas", "Christmas Eve", "a christmas tree", "christmas trees", "father christmas", "new year", "new year's eve", "summer", "summer camp", "beach",
		"beach house", "jack-o-lantern", "jack o lanterns", "easter egg hunt", "easter bunny", "trick or treat", "halloween party", "happy valentine's day",
		"4th of july", "fourth of july", "Father-Christmas-like", "pre-christmas", "Weihnachtsmann", "noël", "NOËL", "christmas\nx",
	}, subtitleWords...)
	for range generatedCases(60) {
		texts = append(texts, oneOf(random, subtitleWords...)+oneOf(random, " ", "", "-", "'", "_", "1", ".", "\n")+oneOf(random, subtitleWords...)+
			oneOf(random, " of 1999", " of ’19", " of '٣٤", "", "s", " tree"))
	}
	var answers []answer
	for _, text := range texts {
		made := answer{Text: text, Phrases: []string{}, Keywords: []string{}, Objects: []string{}}
		for _, season := range seasonThemes {
			if found, held := season.phrases.find(text); held {
				made.Phrases = append(made.Phrases, season.theme+" "+found)
			}
			if season.keywords.MatchString(text) {
				made.Keywords = append(made.Keywords, season.theme)
			}
			if season.objects != nil && season.objects.MatchString(text) {
				made.Objects = append(made.Objects, season.theme)
			}
		}
		answers = append(answers, made)
	}
	keepCases(t, "themes/phrases.jsonl", answers)
}
