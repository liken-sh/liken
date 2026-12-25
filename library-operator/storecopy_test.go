package main

import "testing"

func TestSeveralWritesHaveOneName(t *testing.T) {
	wrote := func(applied int, after, version int64) writeMade {
		return writeMade{applied: applied, actor: "copy-a", after: after, version: version}
	}
	other := writeMade{applied: 1, actor: "copy-b", after: 2, version: 3}
	cases := []struct {
		name        string
		first, next writeMade
		want        writeMade
	}{
		{name: "two that changed rows", first: wrote(1, 10, 12), next: wrote(2, 12, 15), want: wrote(3, 10, 15)},
		{name: "only the first changed a row", first: wrote(1, 10, 12), next: wrote(0, 14, 14), want: wrote(1, 10, 14)},
		{name: "only the second changed a row", first: wrote(0, 12, 12), next: wrote(1, 12, 13), want: wrote(1, 12, 13)},
		{name: "none changed a row", first: wrote(0, 12, 12), next: wrote(0, 14, 14), want: wrote(0, 14, 14)},
		{name: "the first of a batch", next: wrote(1, 10, 12), want: wrote(1, 10, 12)},
		{name: "the copy became another one in between", first: wrote(1, 10, 12), next: other,
			want: writeMade{applied: 2, actor: "copy-a", after: 10, version: 12}},
	}
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			if got := each.first.and(each.next); got != each.want {
				t.Errorf("the name is %+v, want %+v", got, each.want)
			}
		})
	}
}

// A store whose reads have no cursor gives a write of nothing no name.
func TestAReadNamesWhatTheCopyHeld(t *testing.T) {
	if got, want := (cursor{site: 7, seq: 12}).unchanged(), (writeMade{actor: "7", after: 12, version: 12}); got != want {
		t.Errorf("the name is %+v, want %+v", got, want)
	}
	if got := (cursor{}).unchanged(); got != (writeMade{}) {
		t.Errorf("the name is %+v, want none", got)
	}
}
