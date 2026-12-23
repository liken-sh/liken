package main

// nfotags.go reads and edits the <tag> elements of an .nfo file. Tags are the
// one group of elements that several writers share, so an edit here works on
// one tag at a time, where editElementGroup replaces a whole group.

import (
	"bytes"
	"errors"
	"slices"
	"strings"
)

var nfoTagGroup = elementGroup{owned: []xmlElement{{name: "tag"}}}

// The text of every tag of the document, in its order.
func nfoTags(document []byte) ([]string, error) {
	tags, _, err := tagsAndPlaces(document)
	return tags, err
}

func tagsAndPlaces(document []byte) ([]string, groupPlaces, error) {
	places, err := groupSpans(document, nfoTagGroup)
	if err != nil {
		return nil, places, err
	}
	tags := make([]string, len(places.spans))
	for at, span := range places.spans {
		var tag struct {
			Text string `xml:",chardata"`
		}
		if err := lenientXML(document[span.start:span.end]).Decode(&tag); err != nil {
			return nil, places, err
		}
		tags[at] = strings.TrimSpace(tag.Text)
	}
	return tags, places, nil
}

// editTags adds tags after the last one the document holds, or before the
// root's end tag where it holds none. For each name to drop, it takes out one
// tag of exactly that spelling, with the whitespace that led it. Every other
// byte stays.
func editTags(document []byte, add, drop []string) ([]byte, error) {
	tags, places, err := tagsAndPlaces(document)
	if err != nil {
		return nil, err
	}
	want := slices.Clone(tags)
	gone := map[int]bool{}
	for _, name := range drop {
		for at, tag := range tags {
			if tag == name && !gone[at] {
				gone[at] = true
				want = slices.Delete(want, slices.Index(want, name), slices.Index(want, name)+1)
				break
			}
		}
	}
	out := document
	if len(add) > 0 {
		if out, err = insertTags(document, places, add); err != nil {
			return nil, err
		}
	}
	for at, span := range slices.Backward(places.spans) {
		if gone[at] {
			out = withoutElement(out, span)
		}
	}
	if err := checkTagEdit(document, out, append(want, add...)); err != nil {
		return nil, err
	}
	return out, nil
}

func insertTags(document []byte, places groupPlaces, add []string) ([]byte, error) {
	elements := make([][]byte, len(add))
	for at, name := range add {
		elements[at] = textElement("tag", name)
	}
	if len(places.spans) > 0 {
		last := places.spans[len(places.spans)-1]
		indent := afterLastNewline(trailingWhitespace(document[:last.start]))
		block := append(append([]byte{'\n'}, indent...), elementBlock(elements, indent)...)
		return splice(document, last.end, last.end, block), nil
	}
	if places.rootEnd < 0 {
		return nil, errors.New("the document has no root element with an end tag to insert before")
	}
	spans := documentSpans{start: -1, end: -1, rootEnd: places.rootEnd, firstChild: places.firstChild}
	block := elementBlock(elements, childIndent(document, places.firstChild))
	return splice(document, places.rootEnd, places.rootEnd, spans.insertion(document, block)), nil
}

func withoutElement(document []byte, span elementSpan) []byte {
	return splice(document, span.start-len(trailingWhitespace(document[:span.start])), span.end, nil)
}

// checkTagEdit reads the edited document back. The fact asks about a title
// again every month, so an edit that a reader can't see would be made again
// each time. The document must hold the tags the edit meant, and without its
// tags it must be the document from before without its own.
func checkTagEdit(before, after []byte, want []string) error {
	tags, places, err := tagsAndPlaces(after)
	if err != nil {
		return err
	}
	slices.Sort(tags)
	slices.Sort(want)
	if !slices.Equal(tags, want) {
		return errors.New("the edited document does not read back with the tags that were written")
	}
	held, err := groupSpans(before, nfoTagGroup)
	if err != nil {
		return err
	}
	if !bytes.Equal(withoutTags(before, held), withoutTags(after, places)) {
		return errors.New("the edit would change more of the document than its tags")
	}
	return nil
}

func withoutTags(document []byte, places groupPlaces) []byte {
	for _, span := range slices.Backward(places.spans) {
		document = withoutElement(document, span)
	}
	return document
}
