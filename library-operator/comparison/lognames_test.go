package main

import "testing"

func TestALogNamesATitleOnlyByItsId(t *testing.T) {
	names := namesOf(map[string]map[string]map[string]string{
		"movies": {`"a"`: {"title": `"The Quiet Harbor"`, "path": `"Sets/The Quiet Harbor (1951)"`}, `"b"`: {"title": `"Alien"`}},
		"themes": {`"c"`: {"name": "null"}},
	})
	for line, want := range map[string]int{
		"wrote movie:path:the-quiet-harbor-1951\n":     0,
		"could not read The Quiet Harbor: broken\n":    1,
		"no space left at The Quiet Harbor (1951)/x\n": 1,
		"Alien is too short to tell\n":                 0,
	} {
		if found := linesWith(names, "started\n"+line); len(found) != want {
			t.Errorf("linesWith(%q) = %+v, want %d", line, found, want)
		}
	}
}

func TestOnlyANameThatTheReferenceDoesNotLogIsADifference(t *testing.T) {
	want := []stepOutcome{{Named: []string{"no picture of The Quiet Harbor"}}}
	if found := compareSteps(want, []stepOutcome{{}}); len(found) != 0 {
		t.Errorf("compareSteps = %+v for a log without the name, want nothing", found)
	}
	if found := compareSteps(want, []stepOutcome{{Named: []string{"no picture of The Quiet Harbor", "read The Quiet Harbor"}}}); len(found) != 1 {
		t.Errorf("compareSteps = %+v, want the second line", found)
	}
}
