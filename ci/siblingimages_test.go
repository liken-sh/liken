package main

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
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
		{"a development build after the thousandth", "2026.10.01-001-dev-1001-abcdef03", publishDev,
			[]string{"2026.10.01-001-dev-998-abcdef01", "2026.10.01-001-dev-999-abcdef02"}, "2026.10.01-001-dev-999-abcdef02"},
		{"a development build before the thousandth", "2026.10.01-001-dev-999-abcdef03", publishDev,
			[]string{"2026.10.01-001", "2026.10.01-001-dev-1000-abcdef02"}, "2026.10.01-001"},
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

// kustomize gives a version only to an image that the images field lists.
// An image that is only in a manifest would keep the tag latest in the
// deploy artifact.
func TestADeployListsEachSiblingThatItRuns(t *testing.T) {
	const manifest = "kind: Deployment\nspec:\n  containers:\n    - image: ghcr.io/liken-sh/operator:latest\n---\nkind: DaemonSet\nspec:\n  containers:\n    - image: %s\n"
	const pinned = "[package]\nname = \"helper\"\nversion = \"1.2.3\"\nrevision = 1\n[[outputs.images]]\nname = \"helper\"\ndescription = \"The helper image.\"\n"
	cases := []struct {
		name, image, helper string
		want                string
	}{
		{"a sibling with a tag", "ghcr.io/liken-sh/helper:latest", "", "helper"},
		{"a sibling with no tag", "ghcr.io/liken-sh/helper", "", "helper"},
		{"a sibling with a digest", "ghcr.io/liken-sh/helper@sha256:abcd", "", "helper"},
		{"a pinned sibling, whose tag the manifest has", "ghcr.io/liken-sh/helper:1.2.3-1", pinned, ""},
		{"an image of nobody in the repository", "ghcr.io/liken-sh/helper-of-another:latest", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := sidecarTree(t, `"helper"`, fixtureBuildKitImages)
			rewrite(t, root, "operator/deploy/kustomization.yaml", "images:\n  - name: ghcr.io/liken-sh/operator\n    newTag: latest\n")
			rewrite(t, root, "operator/deploy/operator.yaml", fmt.Sprintf(manifest, c.image))
			if c.helper != "" {
				rewrite(t, root, "helper/package.toml", c.helper)
			}
			components, err := LoadComponents(root)
			if err != nil {
				t.Fatalf("loading the components: %v", err)
			}
			_, err = Workflows(root, components)
			if c.want == "" && err != nil {
				t.Errorf("Workflows = %v, want no error", err)
			}
			if want := "operator/deploy names the image " + c.want; c.want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
				t.Errorf("Workflows = %v, want an error with %q", err, want)
			}
		})
	}
}

// A pinned component's version is in its package.toml, and the images of
// the operator's own version would not have that tag.
func TestAPinnedSiblingKeepsItsOwnTag(t *testing.T) {
	root := sidecarTree(t, "", fixtureImages)
	rewrite(t, root, "helper/package.toml", "[package]\nname = \"helper\"\nversion = \"1.2.3\"\nrevision = 1\n[[outputs.images]]\nname = \"helper\"\ndescription = \"The helper image.\"\n")
	p, _, components := fixturePublisher(t, root, nil)
	tags, err := p.deployTags(components["operator"], "2026.10.02-001", publishRelease)
	want := map[string]string{"ghcr.io/liken-sh/operator": "2026.10.02-001", "ghcr.io/liken-sh/operator-deploy": "2026.10.02-001"}
	if err != nil || !maps.Equal(tags, want) {
		t.Errorf("deployTags = %v, %v, want %v", tags, err, want)
	}
}

// rewrite replaces a file of a tree that writeTree made.
func rewrite(t *testing.T, root, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
		t.Fatalf("writing %s: %v", name, err)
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
