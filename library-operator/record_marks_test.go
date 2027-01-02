package main

// The answers for the credits, the intro, and the scene after the credits, from
// every clue that the catalog has.

import (
	"math/rand/v2"
	"testing"
)

type recordedMark struct {
	Path       string   `json:"path"`
	Ordinal    int      `json:"ordinal"`
	Kind       string   `json:"kind"`
	Start      *int64   `json:"start"`
	End        *int64   `json:"end"`
	Source     string   `json:"source"`
	Confidence *float64 `json:"confidence"`
}

func recordedMarks(rows []markRow) []recordedMark {
	marks := []recordedMark{}
	for _, row := range rows {
		marks = append(marks, recordedMark{Path: row.Path, Ordinal: row.Ordinal, Kind: row.Kind, Start: row.Start, End: row.End,
			Source: row.Source, Confidence: row.Confidence})
	}
	return marks
}

type recordedEstimates struct {
	Files []recordedEstimateFile `json:"files"`
	Rows  []recordedMark         `json:"rows"`
}

type recordedEstimateFile struct {
	Path      string         `json:"path"`
	Duration  int64          `json:"duration"`
	Series    string         `json:"series"`
	Season    int            `json:"season"`
	Chapter   int64          `json:"chapter"`
	Intro     timeSpan       `json:"intro"`
	Marks     []recordedMark `json:"marks"`
	Dialogue  string         `json:"dialogue"`
	Faceless  int64          `json:"faceless"`
	Animation bool           `json:"animation"`
}

func TestTheRecordedEstimatesAreCurrent(t *testing.T) {
	random := recordedRandom("estimates")
	var cases []recordedEstimates
	for range generatedCases(60) {
		one := recordedEstimates{Files: []recordedEstimateFile{}}
		var files []estimateFile
		for at := range 1 + random.IntN(4) {
			file := recordedEstimateOf(random, string(rune('a'+(at*7)%5))+".mkv")
			one.Files = append(one.Files, recordedEstimateFile{Path: file.path, Duration: file.duration, Series: file.series,
				Season: file.season, Chapter: file.chapter, Intro: file.intro, Marks: recordedMarks(file.marks),
				Dialogue: recordedDialogue(file.dialogue), Faceless: file.faceless, Animation: file.animation})
			files = append(files, file)
		}
		one.Rows = recordedMarks(markEstimates(files))
		cases = append(cases, one)
	}
	keepCases(t, "marks/estimates.jsonl", cases)
}

func recordedDialogue(dialogue *subtitleDialogue) string {
	if dialogue == nil {
		return ""
	}
	return dialogue.column()
}

func recordedEstimateOf(random *rand.Rand, path string) estimateFile {
	duration := int64(600000 + random.IntN(6000000))
	some := func(from, to float64) int64 {
		return int64(float64(duration) * (from + (to-from)*random.Float64()))
	}
	file := estimateFile{path: path, duration: duration, animation: random.IntN(5) == 0}
	if random.IntN(3) > 0 {
		file.series, file.season = oneOf(random, "tv/a", "tv/b"), 1+random.IntN(2)
	}
	if random.IntN(3) == 0 {
		file.chapter = some(0.4, 1.01)
	}
	if random.IntN(3) == 0 {
		start := some(0, 0.55)
		file.intro = timeSpan{Start: start, End: start + int64(random.IntN(100000)) - 5000}
	}
	if random.IntN(2) == 0 {
		file.faceless = some(0.8, 1)
	}
	for at := range random.IntN(6) {
		kind := oneOf(random, markKindCredits, markKindCredits, markKindIntro, markKindPreview, markKindRecap)
		start := some(0.7, 1)
		if kind == markKindIntro || random.IntN(8) == 0 {
			start = some(0, 0.2)
		}
		end := start + int64(random.IntN(200000)) - 10000
		mark := markRow{Path: path, Ordinal: at, Kind: kind, Start: &start, End: &end, Source: "theintrodb"}
		if random.IntN(5) == 0 {
			mark.Start = nil
		}
		if random.IntN(4) == 0 {
			mark.End = nil
		}
		file.marks = append(file.marks, mark)
	}
	if random.IntN(4) == 0 {
		start, confidence := some(0.4, 1), oneOf(random, 0.2, 0.6, 0.95)
		file.marks = append([]markRow{{Path: path, Ordinal: titlesPlacementOrdinal, Kind: markKindCreditsPlacement,
			Start: &start, Source: markSourceTitles, Confidence: &confidence}}, file.marks...)
	}
	if random.IntN(3) == 0 {
		file.dialogue = &subtitleDialogue{First: int64(random.IntN(90000)), Last: some(0.8, 1)}
		for range random.IntN(4) {
			start := some(0, 1)
			file.dialogue.Gaps = append(file.dialogue.Gaps, timeSpan{Start: start, End: start + int64(30000+random.IntN(100000))})
		}
	}
	return file
}
