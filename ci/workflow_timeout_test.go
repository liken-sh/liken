package main

import (
	"maps"
	"strings"
	"testing"
)

// A build that compiles a toolchain from source runs longer than the
// default limit of the publish job, so its image or its channel output
// sets a timeout for that job. Without one, the job keeps the default.
// The images job takes the limit of each image from the plan's matrix.
func TestABuildThatNeedsMoreTimeRaisesItsJobs(t *testing.T) {
	cases := map[string]struct {
		component, toml, images, publish string
	}{
		"the defaults": {"app",
			"[package]\nname = \"app\"\n[[outputs.images]]\nname = \"app\"\ndescription = \"The app image.\"\n",
			"    timeout-minutes: ${{ matrix.timeout }}\n", "    timeout-minutes: 20\n"},
		"an image that names a timeout": {"app",
			"[package]\nname = \"app\"\n[[outputs.images]]\nname = \"app\"\ndescription = \"The app image.\"\n[[outputs.images]]\nname = \"daemons\"\ndescription = \"The daemons image.\"\ntimeout = 100\n",
			"    timeout-minutes: ${{ matrix.timeout }}\n", "    timeout-minutes: 100\n"},
		"a channel that names a timeout": {"os",
			"[package]\nname = \"os\"\n[outputs]\nchannel = true\ntimeout = 90\n",
			"", "    timeout-minutes: 90\n"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			root := writeTree(t, map[string]string{c.component + "/package.toml": c.toml, "toolchains/images.toml": fixtureBuildKitImages})
			components, err := LoadComponents(root)
			if err != nil {
				t.Fatalf("loading the components: %v", err)
			}
			files, err := Workflows(root, components)
			if err != nil {
				t.Fatalf("generating the workflows: %v", err)
			}
			text := string(files[".github/workflows/component-"+c.component+".yaml"])
			images := "  images:\n    name: ${{ matrix.image }}\n    if: ${{ inputs.stage == 'check' && fromJSON(inputs.images)[0] != null }}\n    runs-on: ubuntu-26.04\n"
			if c.images != "" && !strings.Contains(text, images+c.images) {
				t.Errorf("the images job lacks %q, want it in:\n%s", c.images, text)
			}
			publish := text[strings.Index(text, "  publish:\n"):]
			if !strings.Contains(publish, "    runs-on: ubuntu-26.04\n"+c.publish) {
				t.Errorf("the publish job lacks %q, want it in:\n%s", c.publish, publish)
			}
		})
	}
}

// One image that compiles for an hour raises only its own limit, so a
// stuck build of a small image beside it still stops early.
func TestEachImageHasItsOwnLimit(t *testing.T) {
	c := &Component{}
	c.Outputs.Images = []Image{{Name: "app"}, {Name: "daemons", Timeout: 100}, {Name: "small", Timeout: 5}}
	_, images := everything(c)
	got := map[string]int{}
	for _, image := range images {
		got[image.Image] = image.Timeout
	}
	want := map[string]int{"app": 15, "daemons": 100, "small": 15}
	if !maps.Equal(got, want) {
		t.Errorf("the limits of the images are %v, want %v", got, want)
	}
}
