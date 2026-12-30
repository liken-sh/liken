package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	resourceapi "k8s.io/api/resource/v1"
	"sigs.k8s.io/yaml"

	"github.com/liken-sh/liken/recording-operator/recording"
)

var yamlBlock = regexp.MustCompile("(?s)```yaml\n(.*?)```")

// manifestsIn returns each Recording and Recorder that a page shows in full.
func manifestsIn(t *testing.T, page string) []map[string]any {
	t.Helper()
	text, err := os.ReadFile(page)
	if err != nil {
		t.Fatalf("reading %s: %v", page, err)
	}
	var manifests []map[string]any
	for _, block := range yamlBlock.FindAllStringSubmatch(string(text), -1) {
		if !strings.HasPrefix(block[1], "apiVersion: "+recording.APIVersion) {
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
// must accept each one.
func TestTheDocumentedManifestsAreValid(t *testing.T) {
	t.Parallel()
	guides, err := filepath.Glob("docs/content/docs/guides/*.md")
	if err != nil {
		t.Fatalf("listing the guides: %v", err)
	}
	seen := 0
	for _, page := range append(guides, "README.md", "plans/00-design.md") {
		for _, manifest := range manifestsIn(t, page) {
			seen++
			expectErrors(t, validateObject(t, manifest, nil), "")
		}
	}
	if seen == 0 {
		t.Error("the pages show no Recording")
	}
}

// The requests of the claim template have the names that the pod's
// containers use. With another name, no container gets the device.
func TestTheGuideNamesTheRequestsOfTheScreen(t *testing.T) {
	t.Parallel()
	guide, err := os.ReadFile("docs/content/docs/guides/start-and-stop-with-a-keyboard.md")
	if err != nil {
		t.Fatalf("reading the guide: %v", err)
	}
	var requests []string
	for _, block := range yamlBlock.FindAllStringSubmatch(string(guide), -1) {
		var template resourceapi.ResourceClaimTemplate
		if err := yaml.Unmarshal([]byte(block[1]), &template); err != nil || template.Kind != "ResourceClaimTemplate" {
			continue
		}
		for _, request := range template.Spec.Spec.Devices.Requests {
			requests = append(requests, request.Name)
		}
	}
	if want := []string{displayRequest, renderRequest, keyboardRequest}; !slices.Equal(requests, want) {
		t.Errorf("the guide's template has the requests %q, want %q", requests, want)
	}
}

// Troubleshooting starts with a reason that somebody read in the status,
// so the guide has to explain each one.
func TestTheTroubleshootingGuideHasEveryReason(t *testing.T) {
	t.Parallel()
	guide, err := os.ReadFile("docs/content/docs/guides/troubleshoot.md")
	if err != nil {
		t.Fatalf("reading the guide: %v", err)
	}
	source, err := os.ReadFile("reasons.go")
	if err != nil {
		t.Fatalf("reading the reasons: %v", err)
	}
	contract, err := os.ReadFile("recorder/README.md")
	if err != nil {
		t.Fatalf("reading the recorder's reasons: %v", err)
	}
	reasons := regexp.MustCompile(`reason\w+\s+= "(\w+)"`).FindAllStringSubmatch(string(source), -1)
	reasons = append(reasons, regexp.MustCompile("(?m)^\\| `([A-Z]\\w+)` \\|").FindAllStringSubmatch(string(contract), -1)...)
	for _, reason := range reasons {
		if !strings.Contains(string(guide), "`"+reason[1]+"`") {
			t.Errorf("the guide doesn't explain the reason %s", reason[1])
		}
	}
}
