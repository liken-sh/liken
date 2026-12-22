package clienttest

import (
	"embed"
	"encoding/json"
	"fmt"

	"github.com/liken-sh/liken/celestial/plate-solver/client"
)

// Each file has a question and the answer of the real server to it.
// `make answers` writes the answers, and tests/answers.rs checks them.
//
//go:embed answers/*.json
var files embed.FS

// Default has one answer to each question.
type Default struct {
	Ready client.ReadyAnswer
	Stars client.StarsAnswer
	// Solve is a solved frame, the one that Stars has the stars of.
	Solve client.SolveAnswer
}

// Answers returns the default answers. Each call returns a new copy, so a
// test can change it.
func Answers() Default {
	return Default{
		Ready: read[client.ReadyAnswer]("ready"),
		Stars: read[client.StarsAnswer]("stars"),
		Solve: read[client.SolveAnswer]("solve"),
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
