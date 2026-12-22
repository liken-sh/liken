package clienttest

import (
	"embed"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"slices"
	"time"

	"github.com/liken-sh/liken/celestial/sky/client"
)

// Each file has a question and the answer of the real server to it.
// `make answers` writes the answers, and tests/answers.rs checks them.
//
//go:embed answers/*.json
var files embed.FS

// Default has one answer to each question.
type Default struct {
	Position client.PositionAnswer
	Body     client.BodyAnswer
	Rise     client.RiseAnswer
	Night    client.NightAnswer
}

// Answers returns the default answers to questions about a time. Each call
// returns a new copy, so a test can change it.
//
// The times move by the fewest whole days that put the end of the night, and
// every rise and set of a target, after the time asked about. Nothing else
// about the answers changes.
func Answers(asked time.Time) Default {
	answers := Default{
		Position: read[client.PositionAnswer]("position"),
		Body:     read[client.BodyAnswer]("body"),
		Rise:     read[client.RiseAnswer]("rise"),
		Night:    read[client.NightAnswer]("night"),
	}
	move(reflect.ValueOf(&answers.Night).Elem(), daysAfter(answers.Night.End, asked))
	first := slices.MinFunc(times(answers.Rise.Targets), time.Time.Compare)
	move(reflect.ValueOf(&answers.Rise).Elem(), daysAfter(first, asked))
	return answers
}

// times returns every rise and set of some targets.
func times(targets []client.Target) []time.Time {
	var found []time.Time
	for _, target := range targets {
		found = append(found, target.Rises, target.Sets)
	}
	return slices.DeleteFunc(found, time.Time.IsZero)
}

// daysAfter returns how many days put a moment in the 24 hours after a
// time. It counts seconds, because a Duration ends at 292 years and the
// zero time is 2000 years ago.
func daysAfter(moment, asked time.Time) int {
	const day = 24 * 60 * 60
	return int(math.Floor(float64(asked.Unix()-moment.Unix())/day)) + 1
}

// move moves every time in a value by some days, and leaves the zero time,
// which stands for a time that isn't there.
func move(value reflect.Value, days int) {
	switch at, isTime := value.Interface().(time.Time); {
	case isTime && !at.IsZero():
		value.Set(reflect.ValueOf(at.AddDate(0, 0, days)))
	case isTime:
	case value.Kind() == reflect.Struct:
		for _, field := range value.Fields() {
			move(field, days)
		}
	case value.Kind() == reflect.Slice:
		for i := range value.Len() {
			move(value.Index(i), days)
		}
	}
}

// read returns the answer of one file. The files are part of this package,
// so an error is a fault in it.
func read[Answer any](name string) Answer {
	var file struct{ Answer Answer }
	text, err := files.ReadFile("answers/" + name + ".json")
	if err == nil {
		err = json.Unmarshal(text, &file)
	}
	if err != nil {
		panic(fmt.Sprintf("clienttest: reading the default answer to %s: %v", name, err))
	}
	return file.Answer
}
