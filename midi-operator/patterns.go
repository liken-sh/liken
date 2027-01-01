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
	mostForms          = 127 // the highest value of a Control Change
	mostStyles         = 32
	longestPatternName = 63 // of a form and a style too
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
	found, skipped, err := parsePlaylist(body)
	if err != nil {
		return refuse(err)
	}
	for _, each := range skipped {
		report("leaving out an entry of /sequencer.yaml: " + each)
	}
	message, lost := found.pack(longestTermination)
	if lost != "" {
		report("/sequencer.yaml: " + lost)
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

// playlist is what an image can play.
type playlist struct {
	patterns []pattern
	forms    []form
}

// parsePlaylist returns the patterns and the forms that the CRD accepts, and
// why it left out the others.
func parsePlaylist(body []byte) (found playlist, skipped []string, err error) {
	var list struct {
		Patterns []pattern `json:"patterns"`
		Forms    []form    `json:"forms"`
	}
	if err := yaml.Unmarshal(body, &list); err != nil {
		return playlist{}, nil, err
	}
	skip := func(format string, arguments ...any) { skipped = append(skipped, fmt.Sprintf(format, arguments...)) }
	names := map[string]bool{}
	for index, each := range list.Forms {
		switch {
		case each.Name == "" || len(each.Name) > longestPatternName:
			skip("the name of form %d has %d characters, want 1 to %d", index+1, len(each.Name), longestPatternName)
		case names[each.Name]:
			skip("two forms have the name %q", each.Name)
		case each.Number < 1 || each.Number > mostForms:
			skip("the number of the form %q is %d, want 1 to %d", each.Name, each.Number, mostForms)
		case !each.valid():
			skip("the meter of the form %q is %d/%d, want one such as 6/8, or neither number", each.Name, each.Beats, each.Unit)
		case len(found.forms) == mostForms:
			skip("the form %q comes after the first %d", each.Name, mostForms)
		default:
			names[each.Name] = true
			each.DefaultFor = each.DefaultFor[:min(len(each.DefaultFor), mostStyles)]
			for at := range each.DefaultFor {
				each.DefaultFor[at] = truncate(each.DefaultFor[at], longestPatternName)
			}
			found.forms = append(found.forms, each)
		}
	}
	names = map[string]bool{}
	for index, each := range list.Patterns {
		switch {
		case each.Name == "" || len(each.Name) > longestPatternName:
			skip("the name of pattern %d has %d characters, want 1 to %d", index+1, len(each.Name), longestPatternName)
		case names[each.Name]:
			skip("two patterns have the name %q", each.Name)
		case each.Program < 1 || each.Program > 128:
			skip("the program of %q is %d, want 1 to 128", each.Name, each.Program)
		case !each.valid():
			skip("the meter of %q is %d/%d, want one such as 6/8, or neither number", each.Name, each.Beats, each.Unit)
		case len(found.patterns) == mostPatterns:
			skip("%q comes after the first %d", each.Name, mostPatterns)
		default:
			names[each.Name] = true
			each.Style = truncate(each.Style, longestPatternName)
			each.QuarterNotesPerMinute = max(each.QuarterNotesPerMinute, 0)
			if _, has := formNamed(found.forms, each.Form); each.Form != "" && !has {
				skip("the form %q of the pattern %q isn't in the list forms", each.Form, each.Name)
				each.Form = ""
			}
			found.patterns = append(found.patterns, each)
		}
	}
	if len(found.forms) > 0 && len(found.patterns) == 0 {
		skip("the list has %d forms and no pattern, and a form goes with a pattern", len(found.forms))
		found.forms = nil
	}
	return found, skipped, nil
}

// valid reports whether a list may have the meter. Both numbers can be missing.
func (m meter) valid() bool {
	return (m.Beats == 0) == (m.Unit == 0) && m.Beats >= 0 && m.Beats <= 127 && m.Unit >= 0 && m.Unit <= 64 && m.Unit&(m.Unit-1) == 0
}

// packedPattern is a pattern on its way to the matcher. The first one has the
// forms. The releases up to 2027.01.01-001 read a list of patterns, and ignore
// a field that they don't know. So after a rollback, they read this one.
type packedPattern struct {
	pattern
	Forms []form `json:"forms,omitempty"`
}

// pack returns the list as text of at most longest bytes. lost says what
// didn't fit. The last patterns go first, and the forms only when not one
// pattern fits beside them.
func (p playlist) pack(longest int) (message, lost string) {
	packed := make([]packedPattern, len(p.patterns))
	for index, each := range p.patterns {
		packed[index].pattern = each
	}
	for _, forms := range [][]form{p.forms, nil} {
		for count := len(packed); count > 0; count-- {
			packed[0].Forms = forms
			if message = compress(packed[:count]); len(message) > longest {
				continue
			}
			if count < len(packed) {
				lost = fmt.Sprintf("leaving out the last %d patterns, because the list is too long for the pod's status", len(packed)-count)
			}
			if len(forms) < len(p.forms) {
				lost = "leaving out the forms, because the list is too long for the pod's status"
			}
			return message, lost
		}
	}
	if len(packed) > 0 {
		lost = "leaving out the whole list, because nothing of it fits the pod's status"
	}
	return "", lost
}

func compress(content any) string {
	var packed bytes.Buffer
	body, _ := json.Marshal(content)
	writer := gzip.NewWriter(&packed)
	_, _ = writer.Write(body)
	_ = writer.Close()
	return base64.StdEncoding.EncodeToString(packed.Bytes())
}

func unpackPlaylist(message string) (playlist, error) {
	if message == "" {
		return playlist{}, nil
	}
	packed, err := base64.StdEncoding.DecodeString(message)
	if err != nil {
		return playlist{}, err
	}
	reader, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return playlist{}, err
	}
	body, err := io.ReadAll(io.LimitReader(reader, largestList))
	if err != nil {
		return playlist{}, err
	}
	var patterns []packedPattern
	if err := json.Unmarshal(body, &patterns); err != nil {
		return playlist{}, err
	}
	var found playlist
	for _, each := range patterns {
		found.patterns, found.forms = append(found.patterns, each.pattern), append(found.forms, each.Forms...)
	}
	return found, nil
}

// playsOf returns what the init container of a pod reported, and why
// there is no list when it refused the file. known is false until it
// ended.
func playsOf(p *pod) (found playlist, refused string, known bool) {
	for _, each := range p.Status.InitContainerStatuses {
		if each.Name == patternsContainer && each.State.Terminated != nil && each.State.Terminated.ExitCode == 0 {
			if why, is := strings.CutPrefix(each.State.Terminated.Message, refusedList); is {
				return playlist{}, why, true
			}
			// A message that nobody can read is as good as no list.
			found, _ = unpackPlaylist(each.State.Terminated.Message)
			return found, "", true
		}
	}
	return playlist{}, "", false
}
