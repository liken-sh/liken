package webfont

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/liken-sh/liken/brand"
)

const twoStyles = `
@font-face { font-style: normal; unicode-range: U+0020-007E; }
@font-face { font-style: normal; unicode-range: U+2192, U+2197; }
@font-face { font-style: italic; unicode-range: U+0020-007E, U+2197; }
`

func TestMissingReportsACharacterThatAStyleDoesNotHave(t *testing.T) {
	faces, err := readFaces(twoStyles)
	if err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]string{
		"plain text\n":         "",
		"out \u2197":           "",
		"next \u2192":          "\u2192",
		"\u6771 \u4eac \u6771": "\u4eac\u6771",
	} {
		if got := string(missing(faces, text)); got != want {
			t.Errorf("the missing characters of %q are %q, want %q", text, got, want)
		}
	}
}

func TestReadFacesRefusesARuleThatItCannotRead(t *testing.T) {
	for name, css := range map[string]string{
		"no rule":     "body { color: red; }",
		"no range":    "@font-face { font-style: normal; }",
		"a wildcard":  "@font-face { font-style: normal; unicode-range: U+4??; }",
		"no style":    "@font-face { unicode-range: U+0020; }",
		"lower case":  "@font-face { font-style: normal; unicode-range: u+20; }",
		"not a range": "@font-face { font-style: normal; unicode-range: all; }",
	} {
		if faces, err := readFaces(css); err == nil {
			t.Errorf("%s: read %v, want an error", name, faces)
		}
	}
}

func TestMissingFromHTMLReadsOnlyTheTextThatThePageDraws(t *testing.T) {
	for page, want := range map[string]string{
		"<p>a &rarr; b</p>":             "",
		"<p>\u6771</p>":                 "\u6771",
		"<p>&#x6771;</p>":               "\u6771",
		"<title>\u6771</title><p>a</p>": "",
		"<pre class=\"x\">\u6771\n</pre><code>\u6771</code>": "",
		"<!-- \u6771 --><p title=\"\u6771\">a</p>":           "",
		`<style>a::after { content: "\6771"; }</style>`:      "\u6771",
		`<style>a::after { content: "\2197"; }</style>`:      "",
		"<style>/* \u6771 */</style>":                        "",
	} {
		if got := string(MissingFromHTML(page)); got != want {
			t.Errorf("the missing characters of %s are %q, want %q", page, got, want)
		}
	}
}

func TestProblemNamesThePageAndTheCharacterAndTheFix(t *testing.T) {
	got := Problem("docs/guides/install.md", []rune{0x6771})
	for _, want := range []string{"docs/guides/install.md", "\u6771 (U+6771)", "brand/theme.md"} {
		if !strings.Contains(got, want) {
			t.Errorf("the message %q does not have %q", got, want)
		}
	}
}

// The sites use the weights 400, 600, and 700. A rule with a smaller range
// makes the browser draw the other weights from the nearest one.
func TestEveryFaceHasEveryWeightOfTheSites(t *testing.T) {
	rules := faceRule.FindAllString(brand.Stylesheet, -1)
	for _, rule := range rules {
		if !strings.Contains(rule, "font-weight: 400 700;") {
			t.Errorf("a rule does not have the weights from 400 to 700:\n%s", rule)
		}
	}
	if len(rules) == 0 {
		t.Error("the stylesheet has no @font-face rule")
	}
}

var fontURL = regexp.MustCompile(`url\("/brand/fonts/([^"]+)"\)`)

// The stylesheet, fonts/web/, and the copies in static/ must agree, or a
// page asks for a font that no site serves. The name of each file has the
// start of its digest.
func TestTheSitesServeTheFontsThatTheStylesheetNames(t *testing.T) {
	var named []string
	for _, url := range fontURL.FindAllStringSubmatch(brand.Stylesheet, -1) {
		named = append(named, url[1])
	}
	slices.Sort(named)
	named = slices.Compact(named)

	for _, dir := range []string{"../fonts/web", "../static/brand/fonts"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.woff2"))
		if err != nil {
			t.Fatal(err)
		}
		var have []string
		for _, file := range files {
			have = append(have, filepath.Base(file))
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256(data)
			if digest := hex.EncodeToString(sum[:])[:8]; !strings.Contains(file, "."+digest+".") {
				t.Errorf("%s has the digest %s; run `make -C brand web-fonts`", file, digest)
			}
		}
		if !slices.Equal(have, named) {
			t.Errorf("%s has %v, and liken.css names %v; run `make -C brand font-copies`", dir, have, named)
		}
	}
}

func TestTheHugoThemeInlinesTheCurrentStylesheet(t *testing.T) {
	copied, err := os.ReadFile("../assets/liken.css")
	if err != nil {
		t.Fatal(err)
	}
	if string(copied) != brand.Stylesheet {
		t.Error("assets/liken.css is not a copy of liken.css; run `make -C brand font-copies`")
	}
}

var templateAction = regexp.MustCompile(`(?s)\{\{.*?\}\}`)

// Every site draws the text of the theme: the templates, the entries of
// the nav, and what the stylesheet writes after a link.
func TestTheWebFontsHaveTheTextOfTheTheme(t *testing.T) {
	theme := map[string]string{"liken.css": "<style>" + brand.Stylesheet + "</style>"}
	for _, dir := range []string{"../layouts", "../data"} {
		err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			data, err := os.ReadFile(path)
			theme[path] = templateAction.ReplaceAllString(string(data), " ")
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for path, text := range theme {
		if missing := MissingFromHTML(text); missing != nil {
			t.Error(Problem(path, missing))
		}
	}
}
