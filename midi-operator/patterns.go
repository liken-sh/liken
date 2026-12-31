package main

// The list of what a Sequencer's image can play. The image has it in the
// file /sequencer.yaml. An init container of the operator's own image
// mounts the Sequencer's image as a volume, reads the file, and writes the
// list as its termination message, which the kubelet puts into the pod's
// status. So nothing has to serve it, and nothing of the image runs.

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

const (
	patternsCommand   = "read-patterns"
	patternsContainer = "patterns"

	// The volume has the image's files under this path.
	imagePath    = "/sequencer"
	patternsFile = imagePath + "/sequencer.yaml"

	// The kubelet cuts a termination message at 4,096 bytes.
	longestTermination = 4096
	// mostPatterns and the others are the limits of the CRD.
	mostPatterns       = 128
	longestPatternName = 63
	// largestList is more than 128 patterns need. The file is somebody
	// else's, and the YAML parser takes about a hundred times its size, so a
	// large one would exceed the memory of the init container.
	largestList = 1 << 16

	// refusedList begins a termination message that has no list, but says
	// why. No list begins with it, because "!" isn't in base64.
	refusedList = "!"
)

// patternsReader is the init container. Its image is the operator's.
func patternsReader(image string) corev1.Container {
	return corev1.Container{
		Name: patternsContainer, Image: image, ImagePullPolicy: corev1.PullIfNotPresent, Args: []string{patternsCommand},
		SecurityContext: &corev1.SecurityContext{
			AllowPrivilegeEscalation: new(false), ReadOnlyRootFilesystem: new(true),
			RunAsNonRoot: new(true), RunAsUser: new(int64(65534)),
			Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
		},
		Resources:    resources("5m", "16Mi", "64Mi"),
		VolumeMounts: []corev1.VolumeMount{{Name: "image", MountPath: imagePath, ReadOnly: true}},
	}
}

// readPatterns writes the list of the file to the termination message, or
// why it can't be read. An image that has no list, or a broken one, still
// plays.
func readPatterns(from, to string, report func(string)) error {
	body, err := readLimited(from)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	refuse := func(why error) error {
		report(fmt.Sprintf("reading the patterns of /sequencer.yaml: %v", why))
		return os.WriteFile(to, []byte(refusedList+truncate(why.Error(), longestTermination/4)), 0o644)
	}
	if err != nil {
		return refuse(err)
	}
	patterns, skipped, err := parsePatterns(body)
	if err != nil {
		return refuse(err)
	}
	for _, each := range skipped {
		report("leaving out a pattern of /sequencer.yaml: " + each)
	}
	message, left := packPatterns(patterns)
	if left < len(patterns) {
		report(fmt.Sprintf("leaving out the last %d patterns of /sequencer.yaml, because the list is too long for the pod's status", len(patterns)-left))
	}
	return os.WriteFile(to, []byte(message), 0o644)
}

// readLimited reads a list, and no more of it than a list can have.
func readLimited(from string) ([]byte, error) {
	file, err := os.Open(from)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, largestList+1))
	if err == nil && len(body) > largestList {
		err = fmt.Errorf("the file has more than %d bytes", largestList)
	}
	return body, err
}

// parsePatterns returns the patterns that the CRD accepts, and why it left
// out the others.
func parsePatterns(body []byte) (patterns []pattern, skipped []string, err error) {
	var list struct {
		Patterns []pattern `json:"patterns"`
	}
	if err := yaml.Unmarshal(body, &list); err != nil {
		return nil, nil, err
	}
	names := map[string]bool{}
	for index, each := range list.Patterns {
		switch {
		case each.Name == "" || len(each.Name) > longestPatternName:
			skipped = append(skipped, fmt.Sprintf("the name of pattern %d has %d characters, want 1 to %d", index+1, len(each.Name), longestPatternName))
		case names[each.Name]:
			skipped = append(skipped, fmt.Sprintf("two patterns have the name %q", each.Name))
		case each.Program < 1 || each.Program > 128:
			skipped = append(skipped, fmt.Sprintf("the program of %q is %d, want 1 to 128", each.Name, each.Program))
		case (each.Beats == 0) != (each.Unit == 0) || each.Beats < 0 || each.Beats > 127 || each.Unit < 0 || each.Unit > 64 || each.Unit&(each.Unit-1) != 0:
			skipped = append(skipped, fmt.Sprintf("the meter of %q is %d/%d, want one such as 6/8, or neither number", each.Name, each.Beats, each.Unit))
		case len(patterns) == mostPatterns:
			skipped = append(skipped, fmt.Sprintf("%q comes after the first %d", each.Name, mostPatterns))
		default:
			names[each.Name] = true
			each.Style = truncate(each.Style, longestPatternName)
			each.QuarterNotesPerMinute = max(each.QuarterNotesPerMinute, 0)
			patterns = append(patterns, each)
		}
	}
	return patterns, skipped, nil
}

// packPatterns returns the list as text that fits a termination message,
// and how many patterns it has.
func packPatterns(patterns []pattern) (message string, count int) {
	return packInto(patterns, longestTermination)
}

func packInto(patterns []pattern, longest int) (message string, count int) {
	for count = len(patterns); count > 0; count-- {
		var packed bytes.Buffer
		body, _ := json.Marshal(patterns[:count])
		writer := gzip.NewWriter(&packed)
		_, _ = writer.Write(body)
		_ = writer.Close()
		if message = base64.StdEncoding.EncodeToString(packed.Bytes()); len(message) <= longest {
			return message, count
		}
	}
	return "", 0
}

func unpackPatterns(message string) ([]pattern, error) {
	if message == "" {
		return nil, nil
	}
	packed, err := base64.StdEncoding.DecodeString(message)
	if err != nil {
		return nil, err
	}
	reader, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, err
	}
	body, err := io.ReadAll(io.LimitReader(reader, largestList))
	if err != nil {
		return nil, err
	}
	var patterns []pattern
	return patterns, json.Unmarshal(body, &patterns)
}

// patternsOf returns what the init container of a pod reported, and why
// there is no list when it refused the file. known is false until it
// ended.
func patternsOf(p *pod) (patterns []pattern, refused string, known bool) {
	for _, each := range p.Status.InitContainerStatuses {
		if each.Name == patternsContainer && each.State.Terminated != nil && each.State.Terminated.ExitCode == 0 {
			if why, is := strings.CutPrefix(each.State.Terminated.Message, refusedList); is {
				return nil, why, true
			}
			// A message that nobody can read is as good as no list.
			patterns, _ = unpackPatterns(each.State.Terminated.Message)
			return patterns, "", true
		}
	}
	return nil, "", false
}
