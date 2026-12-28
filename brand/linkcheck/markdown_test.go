package linkcheck

import (
	"reflect"
	"testing"
)

// Goldmark computes a heading's id from its rendered text, so the
// inline syntax must be removed before Anchor sees it. Backticks and
// emphasis markers disappear, a link becomes its text, and a trailing
// attribute block disappears. A braced path template is text and
// stays.
func TestStripInline(t *testing.T) {
	for raw, want := range map[string]string{
		"The `liken` command":                         "The liken command",
		"Some *emphasis* and _more_":                  "Some emphasis and more",
		"A [link](https://example.com/x)":             "A link",
		"plain":                                       "plain",
		"`GET` `/v1/thing` {data-method=GET}":         "GET /v1/thing",
		"`GET` `/v1/things/{name}` {data-method=GET}": "GET /v1/things/{name}",
		"A heading {#its-own-id}":                     "A heading",
		"A heading {.a-class}":                        "A heading",
		"Take one of {this, that}":                    "Take one of {this, that}",
	} {
		if got := stripInline(raw); got != want {
			t.Errorf("stripInline(%q) = %q, want %q", raw, got, want)
		}
	}
}

// pageAnchors reads a page the way Goldmark does. Front matter and
// fenced code contain no headings, and a repeated heading gets a
// numbered id.
func TestPageAnchorsCollectsHeadingIDs(t *testing.T) {
	page := []byte(`---
title: p
---

# The ` + "`liken`" + ` command

## First, run it

` + "```" + `sh
# a shell comment, not a heading
` + "```" + `

## Repeated

## Repeated

| <span id="spec--features"></span>` + "`features`" + ` | object | no | a row |
`)
	got := pageAnchors(page)
	want := map[string]bool{
		"the-liken-command": true,
		"first-run-it":      true,
		"repeated":          true,
		"repeated-1":        true,
		"spec--features":    true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("pageAnchors = %v, want %v", got, want)
	}
}

// internalLinks finds every link whose target starts with a slash,
// including image links and links with a title. It skips external
// links and links inside fenced code.
func TestInternalLinksFindsAbsoluteTargets(t *testing.T) {
	page := []byte(`Read [the guide](/docs/guides/install/) and
[one section](/docs/reference/cluster/#spec), but not
[upstream](https://example.com/) or [mail](mailto:x@y.z).

![the mark](/brand/liken.svg "A patch of crustose lichen.")

` + "```" + `
[not real](/docs/nowhere/)
` + "```" + `
`)
	got := internalLinks(page)
	want := []string{
		"/docs/guides/install/",
		"/docs/reference/cluster/#spec",
		"/brand/liken.svg",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("internalLinks = %v, want %v", got, want)
	}
}

func TestDrawnTextLeavesOutCodeAndLinkTargets(t *testing.T) {
	for page, want := range map[string]string{
		"---\ntitle: A\nlinkTitle: B\nweight: 1\n---\ntext\n": " A\n B\ntext\n",
		"---\nweight: 1\n---\ntext\n\ntitle: C\n":             "text\n\ntitle: C\n",
		"a `code` b ``co`de`` c":                              "a  b  c",
		"a `code that\nwraps` b":                              "a  b",
		"a lone ` mark\n\nand another ` mark":                 "a lone  mark\n\nand another  mark",
		"a ``mark ` of two":                                   "a mark  of two",
		"```sh\ncode\n```\ntext":                              "text",
		"[a link](/docs/) here":                               "[a link] here",
		"~~~\n├── b\n~~~\ntext":                               "text",
		"````md\n```\n├── b\n```\n````\ntext":                 "text",
		"```\n~~~\n├── b\n```\ntext":                          "text",
		"files:\n\n    ├── b\n\n      └── c\n\ntext":          "files:\n\n\n\ntext",
		"a paragraph\n    that wraps":                         "a paragraph\n    that wraps",
		"- an item\n\n    and its text\n\ntext":               "- an item\n\n    and its text\n\ntext",
		"1. an item\n\ntext\n\n    ├── b":                     "1. an item\n\ntext\n",
	} {
		if got := drawnText([]byte(page)); got != want {
			t.Errorf("the drawn text of %q is %q, want %q", page, got, want)
		}
	}
}
