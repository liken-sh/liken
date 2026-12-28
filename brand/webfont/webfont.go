// Package webfont reports the characters that the web fonts of the sites
// do not have.
//
// All the text of the sites except code is in the font family that
// liken.css declares with @font-face rules. A browser draws a character
// that no rule covers in a font of the reader's system, so the character
// looks different on each machine, and it is an empty box on a machine
// with no font for it. Nothing reports that when a site is built. So the
// tests of each manual, the theme, the release channel, and the coverage
// report call this package.
//
// The package reads the unicode-range of each rule and never a font file.
// fonts/web/make.py writes the rules, and lists only the characters that
// a file has.
package webfont

import (
	"fmt"
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/liken-sh/liken/brand"
)

// span is a range of characters, with both ends in it.
type span struct{ first, last rune }

// face is one @font-face rule.
type face struct {
	style string
	spans []span
}

var (
	faceRule     = regexp.MustCompile(`@font-face\s*\{([^}]*)\}`)
	faceStyle    = regexp.MustCompile(`font-style:\s*([^;]+);`)
	faceRange    = regexp.MustCompile(`unicode-range:\s*([^;]+);`)
	unicodeRange = regexp.MustCompile(`^U\+([0-9A-F]+)(?:-([0-9A-F]+))?$`)
)

// readFaces reads the @font-face rules of a stylesheet.
func readFaces(css string) ([]face, error) {
	var faces []face
	for _, rule := range faceRule.FindAllStringSubmatch(css, -1) {
		style, ranges := faceStyle.FindStringSubmatch(rule[1]), faceRange.FindStringSubmatch(rule[1])
		if style == nil || ranges == nil {
			return nil, fmt.Errorf("a @font-face rule has no font-style or no unicode-range: %s", rule[0])
		}
		f := face{style: style[1]}
		for _, text := range strings.Split(ranges[1], ",") {
			m := unicodeRange.FindStringSubmatch(strings.TrimSpace(text))
			if m == nil {
				return nil, fmt.Errorf("the unicode-range %q is not in the form that fonts/web/make.py writes", text)
			}
			if m[2] == "" {
				m[2] = m[1]
			}
			first, _ := strconv.ParseInt(m[1], 16, 32)
			last, _ := strconv.ParseInt(m[2], 16, 32)
			f.spans = append(f.spans, span{rune(first), rune(last)})
		}
		faces = append(faces, f)
	}
	if len(faces) == 0 {
		return nil, fmt.Errorf("the stylesheet has no @font-face rule")
	}
	return faces, nil
}

// siteFaces are the rules of liken.css. The stylesheet is a part of the
// program, so an error in it is a mistake in this repository.
var siteFaces = sync.OnceValue(func() []face {
	faces, err := readFaces(brand.Stylesheet)
	if err != nil {
		panic("brand/liken.css: " + err.Error())
	}
	return faces
})

// Missing returns the characters of text that the web fonts do not have,
// in order and each one once. A character must be in both the upright and
// the italic style, because a browser that finds it in only one of them
// draws the other style in a font of the system.
func Missing(text string) []rune {
	return missing(siteFaces(), text)
}

func missing(faces []face, text string) []rune {
	styles := map[string][]span{}
	for _, f := range faces {
		styles[f.style] = append(styles[f.style], f.spans...)
	}
	var out []rune
	for _, char := range text {
		if unicode.IsControl(char) || slices.Contains(out, char) {
			continue
		}
		for _, spans := range styles {
			if !slices.ContainsFunc(spans, func(s span) bool { return s.first <= char && char <= s.last }) {
				out = append(out, char)
				break
			}
		}
	}
	slices.Sort(out)
	return out
}

var (
	// Go's regexp package has no reference to an earlier group, so each
	// element has its own alternative.
	undrawn = regexp.MustCompile(`(?is)<!--.*?-->|<style\b.*?</style>|<title\b.*?</title>|<pre\b.*?</pre>|<code\b.*?</code>`)
	tag     = regexp.MustCompile(`(?s)</?[a-zA-Z!][^>]*>`)

	styleElement = regexp.MustCompile(`(?is)<style\b[^>]*>(.*?)</style>`)
	cssContent   = regexp.MustCompile(`\bcontent:\s*"((?:[^"\\]|\\.)*)"`)
	cssEscape    = regexp.MustCompile(`\\([0-9a-fA-F]{1,6})\s?`)
)

// MissingFromHTML returns the characters that the web fonts do not have
// from the text that an HTML page draws. It leaves out code, which is in
// the browser's monospace font, and the title, which the browser draws
// itself. It reads the text that a rule of the page's own style elements
// draws with the content property, such as the arrow after a link.
func MissingFromHTML(page string) []rune {
	var text strings.Builder
	for _, style := range styleElement.FindAllStringSubmatch(page, -1) {
		for _, content := range cssContent.FindAllStringSubmatch(style[1], -1) {
			text.WriteString(cssEscape.ReplaceAllStringFunc(content[1], func(escape string) string {
				char, _ := strconv.ParseInt(strings.TrimSpace(escape[1:]), 16, 32)
				return string(rune(char))
			}))
		}
	}
	page = undrawn.ReplaceAllString(page, " ")
	page = tag.ReplaceAllString(page, " ")
	text.WriteString(html.UnescapeString(page))
	return Missing(text.String())
}

// Problem says that a page has characters that the web fonts do not have,
// and how to add them.
func Problem(page string, missing []rune) string {
	var chars []string
	for _, char := range missing {
		chars = append(chars, fmt.Sprintf("%c (%U)", char, char))
	}
	return fmt.Sprintf("%s has text that the web fonts cannot draw: %s. Write the text without it, or add a font that has it, as \"The web fonts\" in brand/theme.md describes",
		page, strings.Join(chars, ", "))
}
