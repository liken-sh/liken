package main

import (
	"slices"
	"testing"
)

// The operator has nothing to do when a key takes a part out.
func TestAPartThatIsOutIsNoNewsForTheOperator(t *testing.T) {
	t.Parallel()
	before, errBefore := readSplitterState([]byte(`{"state":"playing","parts":[{"name":"vocals","key":"v","out":false}]}`))
	after, errAfter := readSplitterState([]byte(`{"state":"playing","parts":[{"name":"vocals","key":"v","out":true}]}`))
	if errBefore != nil || errAfter != nil || before.differs(after) {
		t.Errorf("a change from %+v to %+v wakes the operator (%v, %v)", before, after, errBefore, errAfter)
	}
}

// The splitter can be newer than the operator, and the screen has only letters.
func TestAKeyThatTheScreenDoesNotHave(t *testing.T) {
	t.Parallel()
	state, err := readSplitterState([]byte(`{"state":"playing","parts":[{"name":"vocals","key":"v"},{"name":"bells","key":"F1"},{"name":"choir","key":"7"},{"name":"horns"}]}`))
	var keys []string
	for _, part := range state.Parts {
		keys = append(keys, part.Key)
	}
	if want := []string{"v", "", "", ""}; err != nil || !slices.Equal(keys, want) {
		t.Errorf("the parts have the keys %q (%v), want %q", keys, err, want)
	}
}
