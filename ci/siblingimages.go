package main

// A component's deploy/ can run the image of another component of the
// repository, such as an operator with sky as its sidecar. The image has
// the other component's version, which is often not the version that the
// deploy artifact is published under.

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"

	"gopkg.in/yaml.v3"
)

// imagePrefix starts the name of each image that the repository publishes.
const imagePrefix = "ghcr.io/liken-sh/"

// kustomizedImages lists the names in the images field of every
// kustomization.yaml under dir, sorted.
func kustomizedImages(dir string) ([]string, error) {
	var names []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "kustomization.yaml" {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var kustomization struct {
			Images []struct {
				Name string `yaml:"name"`
			} `yaml:"images"`
		}
		if err := yaml.Unmarshal(data, &kustomization); err != nil {
			return fmt.Errorf("parsing %s: %w", path, err)
		}
		for _, image := range kustomization.Images {
			names = append(names, image.Name)
		}
		return nil
	})
	slices.Sort(names)
	return slices.Compact(names), err
}

// manifestImages lists the names of the repository's images in the
// manifests under dir, with no tag and no digest. An image is a whole
// value, whatever its field is, so the text of a description that mentions
// one doesn't count.
func manifestImages(dir string) (map[string]bool, error) {
	images := map[string]bool{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".yaml" || d.Name() == "kustomization.yaml" {
			return err
		}
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()
		for documents := yaml.NewDecoder(file); ; {
			var document yaml.Node
			switch err := documents.Decode(&document); {
			case errors.Is(err, io.EOF):
				return nil
			case err != nil:
				return fmt.Errorf("parsing %s: %w", path, err)
			}
			collectImages(&document, images)
		}
	})
	return images, err
}

var imageValue = regexp.MustCompile(`^` + regexp.QuoteMeta(imagePrefix) + `([a-z0-9._-]+)(:[A-Za-z0-9._-]+)?(@sha256:[0-9a-f]+)?$`)

func collectImages(node *yaml.Node, images map[string]bool) {
	if m := imageValue.FindStringSubmatch(node.Value); m != nil {
		images[imagePrefix+m[1]] = true
	}
	for _, child := range node.Content {
		collectImages(child, images)
	}
}

// siblingImages maps each image in the images fields of the component's
// deploy/ that another component publishes to that component. A pinned
// component's image isn't one, because the manifest that runs it names the
// tag that the tree pins.
//
// It fails when the component does not list the other one in [depends].
// Without that, a new version of the image would publish no new deploy
// artifact, and no cluster would run it. It also fails when a manifest runs
// an image that no images field lists, because kustomize would then leave
// the tag of the manifest, latest, in the artifact.
func siblingImages(root string, components map[string]*Component, c *Component) (map[string]*Component, error) {
	siblings := map[string]*Component{}
	if c.Outputs.Deploy == "" {
		return siblings, nil
	}
	dir := filepath.Join(root, c.Dir, c.Outputs.Deploy)
	names, err := kustomizedImages(dir)
	// A deploy/ that doesn't exist runs no image, and its publish fails when
	// it copies the directory.
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	inManifests, err := manifestImages(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, sibling := range sortedComponents(components) {
		if sibling.Name() == c.Name() || sibling.Pinned() {
			continue
		}
		for _, name := range sibling.Packages() {
			if !slices.Contains(names, imagePrefix+name) {
				if inManifests[imagePrefix+name] {
					return nil, fmt.Errorf("%s names the image %s, and the images field of its kustomization.yaml does not list %s, so the deploy artifact would run the manifest's tag", filepath.Join(c.Dir, c.Outputs.Deploy), name, imagePrefix+name)
				}
				continue
			}
			if !slices.Contains(c.Depends.Components, sibling.Name()) {
				return nil, fmt.Errorf("%s runs the image %s, and the [depends] of its package.toml does not list %s", filepath.Join(c.Dir, c.Outputs.Deploy), name, sibling.Name())
			}
			siblings[name] = sibling
		}
	}
	return siblings, nil
}

// deployTags returns the tag for each image of the repository that the
// component's deploy artifact runs, by the image's name. The component's
// own images get the version, and a sibling's image gets its newest
// published version.
func (p Publisher) deployTags(c *Component, version, mode string) (map[string]string, error) {
	tags := map[string]string{}
	for _, name := range c.Packages() {
		tags[imagePrefix+name] = version
	}
	siblings, err := siblingImages(p.Root, p.Components, c)
	if err != nil {
		return nil, err
	}
	for name := range siblings {
		published, err := p.Registry.Tags(name)
		if err != nil {
			return nil, err
		}
		tag := newestForDeploy(published, version)
		if tag == "" && mode == publishDry {
			// The sibling's first publish has not run yet, and a dry run
			// pushes nothing.
			tag = version
		}
		if tag == "" {
			return nil, fmt.Errorf("the deploy artifact of %s at %s runs the image %s, which has no published version at or before it", c.Name(), version, name)
		}
		tags[imagePrefix+name] = tag
	}
	return tags, nil
}

// newestForDeploy returns the newest version among a sibling's tags that is
// not newer than the version of the deploy artifact. A release runs only
// releases. A development build also runs a development build of the
// sibling.
func newestForDeploy(tags []string, version string) string {
	if releaseVersion.MatchString(version) {
		return NewestReleaseAtOrBefore(tags, version)
	}
	newest := ""
	for _, tag := range tags {
		if !releaseVersion.MatchString(tag) && !devVersion.MatchString(tag) {
			continue
		}
		if compareVersions(tag, version) <= 0 && (newest == "" || compareVersions(tag, newest) > 0) {
			newest = tag
		}
	}
	return newest
}

// publishAfter lists the siblings whose publish job must end before the
// component's starts, so the deploy artifact finds the version that the
// same run publishes.
func publishAfter(root string, components map[string]*Component, c *Component) ([]string, error) {
	siblings, err := siblingImages(root, components, c)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, sibling := range siblings {
		names = append(names, sibling.Name())
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}
