package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/liken-sh/liken/studio-operator/studio"
)

var yamlBlock = regexp.MustCompile("(?s)```yaml\n(.*?)```")

// manifestsIn returns each Studio and Mixer that a page shows in full.
func manifestsIn(t *testing.T, page string) []map[string]any {
	t.Helper()
	text, err := os.ReadFile(page)
	if err != nil {
		t.Fatalf("reading %s: %v", page, err)
	}
	var manifests []map[string]any
	for _, block := range yamlBlock.FindAllStringSubmatch(string(text), -1) {
		if !strings.HasPrefix(block[1], "apiVersion: "+studio.APIVersion) {
			continue
		}
		var manifest map[string]any
		if err := yaml.Unmarshal([]byte(block[1]), &manifest); err != nil {
			t.Fatalf("decoding a manifest of %s: %v", page, err)
		}
		manifests = append(manifests, manifest)
	}
	return manifests
}

// People and agents copy the manifests of these pages, so the API server
// must accept each one, and the names in each Studio must resolve.
func TestTheDocumentedManifestsAreValid(t *testing.T) {
	guides, err := filepath.Glob("docs/content/docs/guides/*.md")
	if err != nil {
		t.Fatalf("listing the guides: %v", err)
	}
	crds := map[string]string{studio.StudioKind: studiosCRD, studio.MixerKind: mixersCRD}
	seen := map[string]int{}
	for _, page := range append(guides, "README.md", "plans/00-design.md") {
		for _, manifest := range manifestsIn(t, page) {
			kind := manifest["kind"].(string)
			seen[kind]++
			if errs := validateObject(t, crds[kind], manifest); len(errs) > 0 {
				t.Errorf("the schema refuses a %s in %s: %v", kind, page, errs)
			}
			// A Mixer has no names to resolve.
			if kind == studio.StudioKind {
				if _, err := studio.Resolve(decoded[studio.Studio](t, manifest).Spec); err != nil {
					t.Errorf("the wiring of a Studio in %s: %v", page, err)
				}
			}
		}
	}
	if seen[studio.StudioKind] == 0 || seen[studio.MixerKind] == 0 {
		t.Errorf("the pages show %v manifests, want at least one of each kind", seen)
	}
}

// The other tests evaluate rackSelector against the devices that
// audio-operator publishes, so the guide must show that selector.
func TestTheGuideShowsTheTestedSelector(t *testing.T) {
	manifests := manifestsIn(t, "docs/content/docs/guides/connect-a-mixer.md")
	got := strings.TrimSpace(decoded[studio.Mixer](t, manifests[0]).Spec.Source.Selector)
	if got != rackSelector {
		t.Errorf("the guide shows the selector %q, want %q", got, rackSelector)
	}
}

// decoded returns an object as its type.
func decoded[T any](t *testing.T, object map[string]any) T {
	t.Helper()
	body, err := yaml.Marshal(object)
	if err != nil {
		t.Fatalf("encoding the object: %v", err)
	}
	var out T
	if err := yaml.Unmarshal(body, &out); err != nil {
		t.Fatalf("decoding the object: %v", err)
	}
	return out
}
