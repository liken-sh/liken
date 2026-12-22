package main

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

// sidecarTree is an operator whose deploy/ runs the image of the component
// helper beside its own.
func sidecarTree(t *testing.T, depends, images string) string {
	t.Helper()
	return writeTree(t, map[string]string{
		"helper/package.toml": "[package]\nname = \"helper\"\n[[outputs.images]]\nname = \"helper\"\ndescription = \"The helper image.\"\n",
		"helper/Dockerfile":   "FROM scratch\n",
		"operator/package.toml": "[package]\nname = \"operator\"\n[depends]\ncomponents = [" + depends + "]\n[outputs]\ndeploy = \"deploy\"\n" +
			"[[outputs.images]]\nname = \"operator\"\ndescription = \"The operator image.\"\n",
		"operator/Dockerfile": "FROM scratch\n",
		"operator/deploy/kustomization.yaml": `images:
  - name: ghcr.io/liken-sh/operator
    newTag: latest
  - name: ghcr.io/liken-sh/helper
    newTag: latest
`,
		"liken/flux/VERSION":     testFlux + "\n",
		"toolchains/images.toml": images,
	})
}

func TestTheDeployArtifactRunsTheNewestVersionOfASibling(t *testing.T) {
	published := []string{"latest", "2026.09.27-001", "2026.10.01-001", "2026.10.01-001-dev-004-abcdef01", "2026.10.01-001-dev-020-abcdef02", "2026.10.03-001"}
	cases := []struct {
		name          string
		version, mode string
		published     []string
		want          string
	}{
		{"a release that the sibling is not part of", "2026.10.02-001", publishRelease, published, "2026.10.01-001"},
		{"a release that the sibling is part of", "2026.10.03-001", publishRelease, published, "2026.10.03-001"},
		{"a development build after one of the sibling", "2026.10.01-001-dev-012-abcdef03", publishDev, published, "2026.10.01-001-dev-004-abcdef01"},
		{"a development build of the commit of the sibling's", "2026.10.01-001-dev-020-abcdef02", publishDev, published, "2026.10.01-001-dev-020-abcdef02"},
		{"a development build before any of the sibling since the release", "2026.10.01-001-dev-002-abcdef04", publishDev, published, "2026.10.01-001"},
		{"a dry run before the sibling's first publish", "2026.10.02-001", publishDry, nil, "2026.10.02-001"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p, _, components := fixturePublisher(t, sidecarTree(t, `"helper"`, fixtureImages), map[string][]string{"helper": c.published})
			got, err := p.deployTags(components["operator"], c.version, c.mode)
			if err != nil {
				t.Fatalf("finding the tags: %v", err)
			}
			if got["ghcr.io/liken-sh/operator"] != c.version || got["ghcr.io/liken-sh/helper"] != c.want {
				t.Errorf("tags = %v, want operator at %s and helper at %s", got, c.version, c.want)
			}
		})
	}
}

// A deploy artifact with an image that nobody can pull would stop the
// operator of every cluster that follows it, so nothing is pushed.
func TestAReleaseNeedsAPublishedSibling(t *testing.T) {
	p, rec, components := fixturePublisher(t, sidecarTree(t, `"helper"`, fixtureImages), map[string][]string{"helper": {"2026.10.01-001-dev-004-abcdef01"}})
	err := p.Publish(components["operator"], "2026.10.02-001", publishRelease)
	if err == nil || !strings.Contains(err.Error(), "runs the image helper, which has no published version") {
		t.Errorf("Publish = %v, want an error that names the image helper", err)
	}
	if pushed := slices.ContainsFunc(rec.commands, func(call string) bool { return strings.HasPrefix(call, "flux push") }); pushed {
		t.Errorf("the publish pushed the deploy artifact: %q", rec.commands)
	}
}

func TestADeployThatRunsASiblingDependsOnIt(t *testing.T) {
	root := sidecarTree(t, "", fixtureImages)
	components, err := LoadComponents(root)
	if err != nil {
		t.Fatalf("loading the components: %v", err)
	}
	if _, err := siblingImages(root, components, components["operator"]); err == nil || !strings.Contains(err.Error(), "does not list helper") {
		t.Errorf("siblingImages = %v, want an error that names helper", err)
	}
}

// The operator publishes after the sibling, so the deploy artifact finds
// the version that the same run publishes.
func TestAnOperatorPublishesAfterItsSibling(t *testing.T) {
	root := sidecarTree(t, `"helper"`, fixtureBuildKitImages)
	components, err := LoadComponents(root)
	if err != nil {
		t.Fatalf("loading the components: %v", err)
	}
	files, err := Workflows(root, components)
	if err != nil {
		t.Fatalf("rendering the workflows: %v", err)
	}
	publish := regexp.MustCompile(`(?m)^  operator-publish:\n    needs: \[(.*)\]$`).FindSubmatch(files[".github/workflows/ci.yaml"])
	if publish == nil || !slices.Contains(strings.Split(string(publish[1]), ", "), "helper-publish") {
		t.Errorf("operator-publish needs %q, want helper-publish among them", publish)
	}
}
