package docs

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// render builds a site of one page with the brand theme, and returns the
// HTML of the page. The theme is in the brand component, which has no
// Hugo, so the tests of its templates run here with the Hugo that this
// module pins.
func render(t *testing.T, markdown string) string {
	t.Helper()
	themes, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	site := t.TempDir()
	for name, text := range map[string]string{
		"hugo.yaml":         "baseURL: https://liken.sh/\ntheme: brand\nthemesDir: " + themes + "\n",
		"content/_index.md": markdown,
	} {
		path := filepath.Join(site, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("go", "tool", "hugo", "build", "--quiet", "--source", site, "--destination", filepath.Join(site, "out"))
	if message, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building the site: %v: %s", err, message)
	}
	page, err := os.ReadFile(filepath.Join(site, "out", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	return string(page)
}

// A browser draws a newline as a space. So a newline at the end of a
// render hook's output puts a space between a link and the comma or the
// period after it.
func TestTheThemePutsNoSpaceAfterALinkOrAnImage(t *testing.T) {
	page := render(t, "[a](/x/), [b](/y/).\n\n![c](/z.svg), ![d](/z.svg).\n")
	for _, want := range []string{
		`<p><a href="/x/">a</a>, <a href="/y/">b</a>.</p>`,
		`<p><img src="/z.svg" alt="c">, <img src="/z.svg" alt="d">.</p>`,
	} {
		if !strings.Contains(page, want) {
			_, main, _ := strings.Cut(page, "<main>")
			main, _, _ = strings.Cut(main, "</main>")
			t.Errorf("the page does not have %s:\n%s", want, main)
		}
	}
}
