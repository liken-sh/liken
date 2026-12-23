package main

// What these tests read: a tag goes in or out of an .nfo file, and every other
// byte stays.

import "testing"

func TestAnEditOfTagsLeavesEveryOtherByte(t *testing.T) {
	cases := []struct {
		name      string
		document  string
		add, drop []string
		want      string
	}{
		{
			name:     "after the tags another writer put there",
			document: "<movie>\n  <title>Tower Nine</title>\n  <tag>Favorite</tag>\n  <year>1988</year>\n</movie>\n",
			add:      []string{"heist", "cat & mouse"},
			want: "<movie>\n  <title>Tower Nine</title>\n  <tag>Favorite</tag>\n  <tag>heist</tag>\n" +
				"  <tag>cat &amp; mouse</tag>\n  <year>1988</year>\n</movie>\n",
		},
		{
			name:     "at the end of a document with none",
			document: "<movie>\n  <title>Tower Nine</title>\n</movie>\n",
			add:      []string{"heist", "elevator"},
			want:     "<movie>\n  <title>Tower Nine</title>\n  <tag>heist</tag>\n  <tag>elevator</tag>\n</movie>\n",
		},
		{
			name:     "out from between two others",
			document: "<movie>\n  <tag>Favorite</tag>\n  <tag>heist</tag>\n  <tag>elevator</tag>\n</movie>\n",
			drop:     []string{"heist"},
			want:     "<movie>\n  <tag>Favorite</tag>\n  <tag>elevator</tag>\n</movie>\n",
		},
		{
			name:     "one in and the last one out",
			document: "<movie>\n  <tag>Favorite</tag>\n  <tag>heist</tag>\n</movie>\n",
			add:      []string{"elevator"}, drop: []string{"heist"},
			want: "<movie>\n  <tag>Favorite</tag>\n  <tag>elevator</tag>\n</movie>\n",
		},
		{
			name:     "a tag inside another element is not the title's",
			document: "<movie>\n  <set>\n    <tag>heist</tag>\n  </set>\n</movie>\n",
			drop:     []string{"heist"},
			want:     "<movie>\n  <set>\n    <tag>heist</tag>\n  </set>\n</movie>\n",
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got, err := editTags([]byte(test.document), test.add, test.drop)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != test.want {
				t.Errorf("the edit wrote\n%s\nwant\n%s", got, test.want)
			}
		})
	}
}

func TestADocumentWithNoRootTakesNoTag(t *testing.T) {
	if _, err := editTags([]byte("<?xml version=\"1.0\"?>\n"), []string{"heist"}, nil); err == nil {
		t.Error("the edit reported no error, want one")
	}
}

// The parser reads more than well-formed XML, and it can answer a place for
// the root's end tag where there is none. An edit there would land outside
// the root, where no reader finds it, and the next ask would add it again.
func TestAnEditOutsideTheRootIsRefused(t *testing.T) {
	documents := map[string]string{
		"a root that closes itself":  "<movie/>\n",
		"a child with no end tag":    "<movie>\n  <title>Tower Nine</title>\n  <year>1988\n</movie>\n",
		"a child with another's tag": "<movie>\n  <title>Tower Nine</titel>\n  <year>1988</year>\n</movie>\n",
		"an owned element with no end tag": "<movie>\n  <plot>A detective\n  <tag>Favorite\n" +
			"  <ratings><rating>\n  <year>1988</year>\n</movie>\n",
		"a second root": "<movie/>\n<movie>\n  <title>Tower Nine</title>\n</movie>\n",
	}
	edits := map[string]func(document []byte) ([]byte, error){
		"tags": func(document []byte) ([]byte, error) { return editTags(document, []string{"heist"}, nil) },
		"one element": func(document []byte) ([]byte, error) {
			return editElement(document, xmlElement{name: "plot"}, []byte("<plot>A detective is trapped.</plot>"))
		},
		"a group": func(document []byte) ([]byte, error) {
			return editElementGroup(document, elementGroup{owned: []xmlElement{{name: "plot"}}},
				[][]byte{[]byte("<plot>A detective is trapped.</plot>")})
		},
		"a group under a parent": func(document []byte) ([]byte, error) {
			return editElementGroup(document, elementGroup{parent: "ratings", owned: []xmlElement{{name: "rating"}}},
				[][]byte{[]byte("<rating><value>7.1</value></rating>")})
		},
	}
	for name, document := range documents {
		for edit, run := range edits {
			t.Run(name+", "+edit, func(t *testing.T) {
				if got, err := run([]byte(document)); err == nil {
					t.Errorf("the edit wrote\n%s\nwant an error", got)
				}
			})
		}
	}
}

func TestAnEditThatDoesNotReadBackIsRefused(t *testing.T) {
	before := "<movie>\n  <title>Tower Nine</title>\n  <tag>Favorite</tag>\n</movie>\n"
	cases := map[string]string{
		"the added tag is missing": before,
		"the dropped tag remains":  "<movie>\n  <title>Tower Nine</title>\n  <tag>Favorite</tag>\n  <tag>heist</tag>\n</movie>\n",
		"the title is gone":        "<movie>\n  <tag>heist</tag>\n</movie>\n",
		"it is not XML":            "<movie>\n  <tag>heist\u0001</tag>\n</movie>\n",
	}
	for name, after := range cases {
		t.Run(name, func(t *testing.T) {
			if err := checkTagEdit([]byte(before), []byte(after), []string{"heist"}); err == nil {
				t.Error("the check reported no error, want one")
			}
		})
	}
}

// The ledger has the spelling the fact wrote. Another spelling, or a second
// element with the same words, is another writer's.
func TestATagIsDroppedOnceAndByItsOwnSpelling(t *testing.T) {
	document := "<movie>\n  <tag>Heist</tag>\n  <tag>heist</tag>\n  <tag>heist</tag>\n</movie>\n"
	got, err := editTags([]byte(document), nil, []string{"heist"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "<movie>\n  <tag>Heist</tag>\n  <tag>heist</tag>\n</movie>\n"; string(got) != want {
		t.Errorf("the edit wrote\n%s\nwant\n%s", got, want)
	}
}
