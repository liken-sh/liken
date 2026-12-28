package linkcheck

import (
	"slices"
	"testing"
)

func TestCheckManualResolvesEveryLink(t *testing.T) {
	problems := CheckManual("testdata/pass", nil)
	if len(problems) != 0 {
		t.Errorf("the problems are %v, want none", problems)
	}
}

func TestCheckManualReportsBrokenLinks(t *testing.T) {
	problems := CheckManual("testdata/broken", nil)
	want := []string{
		"docs/guides/install.md links /docs/guides/upgrade/: no content file serves /docs/guides/upgrade/",
		`docs/guides/install.md links /docs/guides/install/#the-second-boot: /docs/guides/install/ has no heading with the id "the-second-boot"`,
	}
	if !slices.Equal(problems, want) {
		t.Errorf("the problems are %v, want %v", problems, want)
	}
}

// A link to a file that is not content fails until the caller lists
// its path in exceptions.
func TestCheckManualReportsAnUnexceptedAsset(t *testing.T) {
	problems := CheckManual("testdata/exception", nil)
	want := []string{
		"_index.md links /release.txt: no content file serves /release.txt",
	}
	if !slices.Equal(problems, want) {
		t.Errorf("the problems are %v, want %v", problems, want)
	}
}

func TestCheckManualAcceptsAnExceptedAsset(t *testing.T) {
	problems := CheckManual("testdata/exception", []string{"/release.txt"})
	if len(problems) != 0 {
		t.Errorf("the problems are %v, want none", problems)
	}
}

// A browser draws a character that no web font has in a font of the
// reader's system. Code is in the browser's own font, so its characters
// are not in the message.
func TestCheckManualReportsACharacterThatNoWebFontHas(t *testing.T) {
	problems := CheckManual("testdata/font", nil)
	want := []string{
		"_index.md has text that the web fonts cannot draw: 東 (U+6771). Write the text without it, or add a font that has it, as \"The web fonts\" in brand/theme.md describes",
	}
	if !slices.Equal(problems, want) {
		t.Errorf("the problems are %v, want %v", problems, want)
	}
}
