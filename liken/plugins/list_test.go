package plugins

// These tests cover the list half: reading which CLIs are installed,
// merging them with the operators the cluster runs, and the drift and
// cold-start marks the render draws.

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestInstalledReadsTheDomainsInTheDirectory(t *testing.T) {
	binDir := t.TempDir()
	for _, name := range []string{Name("audio"), Name("library"), "kubectl", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(binDir, name), []byte("x"), 0o755); err != nil {
			t.Fatalf("writing %s: %v", name, err)
		}
	}
	got, err := Installed(binDir)
	if err != nil {
		t.Fatalf("reading %s: %v", binDir, err)
	}
	if !slices.Equal(got, []string{"audio", "library"}) {
		t.Fatalf("the domains are %v, want [audio library]", got)
	}
}

func TestInstalledReadsAMissingDirectoryAsEmpty(t *testing.T) {
	got, err := Installed(filepath.Join(t.TempDir(), "absent"))
	if err != nil || len(got) != 0 {
		t.Fatalf("the result is %v and the error is %v, want no domains and no error", got, err)
	}
}

func TestMergeUnionsBothSides(t *testing.T) {
	installed := map[string]string{"audio": "2026.09.03-007", "display": "2026.09.02-001"}
	operators := map[string]string{"audio": "2026.09.03-007", "library": "2026.09.03-007"}
	got := Merge(installed, operators)

	want := []Entry{
		{Domain: "audio", CLIVersion: "2026.09.03-007", OperatorVersion: "2026.09.03-007"},
		{Domain: "display", CLIVersion: "2026.09.02-001", OperatorVersion: ""},
		{Domain: "library", CLIVersion: "", OperatorVersion: "2026.09.03-007"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("the entries are %v, want %v", got, want)
	}
}

func TestEntryDriftAndMissing(t *testing.T) {
	cases := []struct {
		name    string
		entry   Entry
		drift   bool
		missing bool
	}{
		{"matched", Entry{"audio", "v1", "v1"}, false, false},
		{"drifted", Entry{"audio", "v1", "v2"}, true, false},
		{"missing cli", Entry{"library", "", "v2"}, false, true},
		{"orphan cli", Entry{"display", "v1", ""}, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.entry.Drift() != c.drift {
				t.Errorf("Drift is %v, want %v", c.entry.Drift(), c.drift)
			}
			if c.entry.MissingCLI() != c.missing {
				t.Errorf("MissingCLI is %v, want %v", c.entry.MissingCLI(), c.missing)
			}
		})
	}
}

func TestRenderMarksDriftAndNamesMissingCLIs(t *testing.T) {
	entries := []Entry{
		{Domain: "audio", CLIVersion: "2026.09.03-007", OperatorVersion: "2026.09.03-008"},
		{Domain: "library", CLIVersion: "", OperatorVersion: "2026.09.03-007"},
	}
	var out bytes.Buffer
	Render(entries, &out)
	text := out.String()
	if !strings.Contains(text, "audio") || !strings.Contains(text, "drift") {
		t.Fatalf("drift must be marked:\n%s", text)
	}
	if !strings.Contains(text, "library") || !strings.Contains(text, "liken plugins sync <deployment-dir>") {
		t.Fatalf("got %q, want the missing CLI and liken plugins sync <deployment-dir>", text)
	}
}
