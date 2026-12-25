package docs

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var yamlBlock = regexp.MustCompile("(?ms)^```yaml\n(.*?)^```")

// podSpec is what the check needs of a pod.
type podSpec struct {
	Containers     []container `yaml:"containers"`
	InitContainers []container `yaml:"initContainers"`
	Volumes        []struct {
		Name     string `yaml:"name"`
		EmptyDir any    `yaml:"emptyDir"`
	} `yaml:"volumes"`
}

type container struct {
	Name            string `yaml:"name"`
	SecurityContext struct {
		ReadOnlyRootFilesystem bool `yaml:"readOnlyRootFilesystem"`
	} `yaml:"securityContext"`
	VolumeMounts []struct {
		Name      string `yaml:"name"`
		MountPath string `yaml:"mountPath"`
		ReadOnly  bool   `yaml:"readOnly"`
	} `yaml:"volumeMounts"`
}

// SQLite writes temporary files, and with the triggers of the operator it needs
// them more often. Without a place for them, a write fails with "disk I/O error".
func TestExamplePodsHaveAPlaceForTemporaryFiles(t *testing.T) {
	if err := filepath.WalkDir("content", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || filepath.Ext(path) != ".md" {
			return err
		}
		page, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, block := range yamlBlock.FindAllStringSubmatch(string(page), -1) {
			for _, pod := range podsIn(t, path, block[1]) {
				for _, name := range withoutTemporaryFiles(pod) {
					t.Errorf("%s: the container %q has a read-only root file system and no emptyDir at /tmp", path, name)
				}
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// podsIn finds each pod in the objects of a block, also inside a Deployment or a CronJob.
func podsIn(t *testing.T, path, block string) (pods []podSpec) {
	t.Helper()
	var look func(*yaml.Node)
	look = func(n *yaml.Node) {
		var pod podSpec
		if n.Kind == yaml.MappingNode && n.Decode(&pod) == nil && len(pod.Containers) > 0 {
			pods = append(pods, pod)
		}
		for _, inner := range n.Content {
			look(inner)
		}
	}
	for objects := yaml.NewDecoder(strings.NewReader(block)); ; {
		var object yaml.Node
		if err := objects.Decode(&object); errors.Is(err, io.EOF) {
			return pods
		} else if err != nil {
			t.Fatalf("%s: a YAML example cannot be read: %v", path, err)
		}
		look(&object)
	}
}

func withoutTemporaryFiles(pod podSpec) (names []string) {
	for _, c := range slices.Concat(pod.InitContainers, pod.Containers) {
		writable := false
		for _, mount := range c.VolumeMounts {
			for _, volume := range pod.Volumes {
				writable = writable || mount.MountPath == "/tmp" && !mount.ReadOnly && mount.Name == volume.Name && volume.EmptyDir != nil
			}
		}
		if c.SecurityContext.ReadOnlyRootFilesystem && !writable {
			names = append(names, c.Name)
		}
	}
	return names
}
