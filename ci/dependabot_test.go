package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// dependabotConfig is the part of dependabot.yml that the tests read.
type dependabotConfig struct {
	Version int `yaml:"version"`
	Updates []struct {
		Ecosystem   string   `yaml:"package-ecosystem"`
		Directories []string `yaml:"directories"`
		Limit       *int     `yaml:"open-pull-requests-limit"`
		Schedule    struct {
			Interval string `yaml:"interval"`
		} `yaml:"schedule"`
		Groups map[string]struct {
			AppliesTo string   `yaml:"applies-to"`
			Patterns  []string `yaml:"patterns"`
		} `yaml:"groups"`
		Ignore []struct {
			Name string `yaml:"dependency-name"`
		} `yaml:"ignore"`
	} `yaml:"updates"`
}

// dependabotTree writes a repository with Go modules, the module of a
// manual, a Cargo workspace with a member crate, a standalone crate,
// and a composite action. It also has go.mod and Cargo.lock files that
// the configuration must leave out: in test data, a cache, a plan, and
// a checkout that .gitignore excludes.
func dependabotTree(t *testing.T) string {
	t.Helper()
	root := writeTree(t, map[string]string{
		"go.mod":                            "module root\n",
		"a/go.mod":                          "module a\n",
		"a/docs/go.mod":                     "module a/docs\n",
		"b/Cargo.toml":                      "[workspace]\nmembers = [\"c\"]\n",
		"b/Cargo.lock":                      "version = 4\n",
		"b/c/Cargo.toml":                    "[package]\nname = \"c\"\n",
		"d/Cargo.toml":                      "[package]\nname = \"d\"\n",
		"d/Cargo.lock":                      "version = 4\n",
		"a/testdata/go.mod":                 "module t\n",
		"a/.cache/go.mod":                   "module c\n",
		"a/.gitignore":                      "/download/\n",
		"a/download/go.mod":                 "module x\n",
		"a/download/Cargo.lock":             "version = 4\n",
		"plans/1-history/go.mod":            "module p\n",
		"plans/1-history/Cargo.lock":        "version = 4\n",
		".github/workflows/ci.yaml":         "name: ci\n",
		".github/workflows/cert.yml":        "name: cert\n",
		".github/actions/setup/action.yaml": "name: setup\n",
	})
	return root
}

func readDependabot(t *testing.T, root string) dependabotConfig {
	t.Helper()
	text, err := Dependabot(root)
	if err != nil {
		t.Fatalf("generating dependabot.yml: %v", err)
	}
	var config dependabotConfig
	if err := yaml.Unmarshal(text, &config); err != nil {
		t.Fatalf("dependabot.yml does not parse: %v\n%s", err, text)
	}
	return config
}

// entries gives the ecosystem of each entry, in order, with the
// directories that the entry lists.
func (c dependabotConfig) entries() []string {
	var entries []string
	for _, u := range c.Updates {
		entries = append(entries, u.Ecosystem+" "+strings.Join(u.Directories, " "))
	}
	return entries
}

// Dependabot groups updates only within one entry, so each ecosystem
// has one entry that lists every directory.
func TestDependabotListsEveryModuleAndEveryLockfileInOneEntryForEachEcosystem(t *testing.T) {
	config := readDependabot(t, dependabotTree(t))
	entries := config.entries()
	want := []string{"gomod / /a /a/docs", "cargo /b /d", "github-actions / /.github/actions/setup"}
	if config.Version != 2 || !reflect.DeepEqual(entries, want) {
		t.Errorf("dependabot.yml has version %d and entries %q, want version 2 and %q", config.Version, entries, want)
	}
}

func TestEveryDependabotEntryOpensOnlyGroupedSecurityUpdates(t *testing.T) {
	for _, u := range readDependabot(t, dependabotTree(t)).Updates {
		group, grouped := u.Groups["security"]
		if u.Limit == nil || *u.Limit != 0 || u.Schedule.Interval == "" || len(u.Groups) != 1 || !grouped ||
			group.AppliesTo != "security-updates" || !reflect.DeepEqual(group.Patterns, []string{"*"}) {
			t.Errorf("the entry for %s is %+v, want one group of security updates and a limit of 0", u.Ecosystem, u)
		}
	}
}

// The Kubernetes modules take their version from the k3s release, and
// the flux action reads its version from the flux that the OS ships, so
// Dependabot ignores all of them.
func TestDependabotLeavesThePinsThatFollowAnotherPin(t *testing.T) {
	ignored := map[string][]string{}
	for _, u := range readDependabot(t, dependabotTree(t)).Updates {
		for _, i := range u.Ignore {
			ignored[u.Ecosystem] = append(ignored[u.Ecosystem], i.Name)
		}
	}
	want := map[string][]string{
		"gomod":          {"k8s.io/*", "sigs.k8s.io/*"},
		"github-actions": {fluxActionRepository + "*"},
	}
	if !reflect.DeepEqual(ignored, want) {
		t.Errorf("the ignored dependencies are %q, want %q", ignored, want)
	}
}

// The tree has no Cargo.lock, so it also shows that an ecosystem with
// no directory gets no entry.
func TestDependabotSkipsAModuleThatTheTreeDeleted(t *testing.T) {
	r := newRepo(t, map[string]string{"a/go.mod": "module a\n", "b/go.mod": "module b\n"})
	os.Remove(filepath.Join(r.git.Dir, "b/go.mod"))
	entries := readDependabot(t, r.git.Dir).entries()
	if want := []string{"gomod /a", "github-actions /"}; !reflect.DeepEqual(entries, want) {
		t.Errorf("the entries are %q, want %q", entries, want)
	}
}

// `generate -check` fails for a new module until `make workflows`
// writes its entry, so every module gets security updates.
func TestGenerateCheckFailsForAModuleThatDependabotDoesNotList(t *testing.T) {
	r := planFixture(t)
	os.MkdirAll(filepath.Join(r.git.Dir, ".github/workflows"), 0o755)
	os.MkdirAll(filepath.Join(r.git.Dir, "liken/flux"), 0o755)
	os.WriteFile(filepath.Join(r.git.Dir, fluxVersionFile), []byte(testFlux+"\n"), 0o644)
	os.MkdirAll(filepath.Join(r.git.Dir, "toolchains"), 0o755)
	os.WriteFile(filepath.Join(r.git.Dir, imagesFile), []byte(fixtureBuildKitImages), 0o644)
	w := newFakeEnv(t, &fakeRegistry{})
	if err := w.run([]string{"generate", "-root", r.git.Dir}); err != nil {
		t.Fatalf("generating the workflows: %v", err)
	}
	r.write("operator/go.mod", "module example.com/operator\n")
	err := w.run([]string{"generate", "-root", r.git.Dir, "-check"})
	if err == nil || !strings.Contains(err.Error(), dependabotFile) {
		t.Errorf("generate -check returned %v, want a failure that names %s", err, dependabotFile)
	}
}
