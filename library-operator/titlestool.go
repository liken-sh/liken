package main

// titlestool.go runs the titles tool, the program in titles/ that the titles
// image carries, for the placing of the end titles (titlesplacerun.go). Every
// failure of the tool comes back here with the tool's own words.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// The binary, a variable so a test runs a stand-in in its place.
var titlesBinary = "/titles"

// The most of the tool's stderr an attempt keeps. The tool's error is its
// last line, and the lines before it say what it did, so the end of the text
// is the part to keep.
const titlesReasonLimit = 4096

// One run of the tool that failed: the pass, the exit, and the tool's stderr
// word for word. The error's text ends with the last line of stderr, which is the
// tool's own error.
type titlesFailure struct {
	pass   string
	err    error
	stderr string
}

func (f *titlesFailure) Error() string {
	text := strings.TrimSpace(f.stderr)
	if at := strings.LastIndexByte(text, '\n'); at >= 0 {
		text = text[at+1:]
	}
	return fmt.Sprintf("titles %s: %v: %s", f.pass, f.err, text)
}

// The text an attempt records for a failure: the tool's stderr, or the error
// itself where the tool did not run or ran and said nothing wrong.
func titlesReason(err error) string {
	var failure *titlesFailure
	if !errors.As(err, &failure) || strings.TrimSpace(failure.stderr) == "" {
		return err.Error()
	}
	text := strings.TrimSpace(failure.stderr)
	if len(text) > titlesReasonLimit {
		text = text[len(text)-titlesReasonLimit:]
	}
	return text
}

// One run of the tool, with what it printed, for `place`, which prints its
// answers.
func runTitlesToolOutput(ctx context.Context, args ...string) ([]byte, error) {
	var stdout, stderr bytes.Buffer
	command := exec.CommandContext(ctx, titlesBinary, args...)
	command.Stdout, command.Stderr = &stdout, &stderr
	if err := command.Run(); err != nil {
		return nil, &titlesFailure{pass: args[0], err: err, stderr: stderr.String()}
	}
	return stdout.Bytes(), nil
}
