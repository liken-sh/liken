package main

import (
	"strings"
	"testing"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// The recorder refuses the whole file for a list that is null, and a
// decoder in Go accepts one, so this checks the text.
func TestAnEmptyListInTheSessionFileIsNotNull(t *testing.T) {
	t.Parallel()
	r := tuesdayPractice(func(r *recording.Recording) {
		r.Status.Snapshot = &recording.Snapshot{Source: sourceName, Groups: []recording.Group{{Name: "drums"}}}
	})
	bare := tuesdayPractice(func(r *recording.Recording) { r.Status.Snapshot = &recording.Snapshot{Source: sourceName} })
	for name, file := range map[string]sessionFile{
		"the recorder's": recorderSession(&bare, nil), "the archive's": archiveSession(&bare), "a group without members": archiveSession(&r),
	} {
		t.Run(name, func(t *testing.T) {
			if text := file.configMap(&r).Data[sessionKey]; strings.Contains(text, "null") {
				t.Errorf("the file has a null:\n%s", text)
			}
		})
	}
}
