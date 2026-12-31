package main

// The files that a person gives a Sequencer, such as songs. The program finds them
// in /files, and writes the list of what it can play to /list/sequencer.yaml, again
// each time the files change. The operator's own container in the pod, list, brings
// that list to the pod's status. A termination message is the only text that a
// kubelet passes on, so the container ends once for each new list, and the kubelet
// starts it again. The program runs on and knows nothing of it.
//
// After several lists in a few minutes, the kubelet waits before it starts the
// container, up to 5 minutes. The program plays a new file at once, but it's in
// status.patterns only then.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"

	"github.com/liken-sh/liken/midi-operator/changes"
)

const (
	listCommand   = "watch-list"
	listContainer = "list"

	filesPath = "/files"
	listPath  = "/list"

	// reportedFile has a hash of the last list that the container ended for, and the
	// ID of the machine's boot.
	reportedFile = ".reported"
	// longestRefusals leaves most of the termination message to the patterns.
	longestRefusals = 1000
)

// sequencerFiles is where the files are. The CRD wants exactly one place.
type sequencerFiles struct {
	ConfigMap             *configMapFiles `json:"configMap,omitempty"`
	PersistentVolumeClaim *claimFiles     `json:"persistentVolumeClaim,omitempty"`
}

type configMapFiles struct {
	Name string `json:"name"`
}

type claimFiles struct {
	ClaimName string `json:"claimName"`
}

func (f *sequencerFiles) String() string {
	if f.ConfigMap != nil {
		return fmt.Sprintf("the ConfigMap %q", f.ConfigMap.Name)
	}
	return fmt.Sprintf("the PersistentVolumeClaim %q", f.PersistentVolumeClaim.ClaimName)
}

func (f *sequencerFiles) volume() corev1.VolumeSource {
	if f.ConfigMap != nil {
		// Without the ConfigMap, the program starts all the same, and Ready says that
		// there's nothing to play.
		return corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{
			LocalObjectReference: corev1.LocalObjectReference{Name: f.ConfigMap.Name}, Optional: new(true),
		}}
	}
	return corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: f.PersistentVolumeClaim.ClaimName}}
}

// addTo puts the files into the pod of a program. The files can hide the ones that the
// image has and lists, so nothing reads the image's own list. image is the operator's.
func (f *sequencerFiles) addTo(program *corev1.PodSpec, image string) {
	program.Volumes = []corev1.Volume{
		{Name: "files", VolumeSource: f.volume()},
		{Name: "list", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
	}
	program.Containers[0].VolumeMounts = []corev1.VolumeMount{{Name: "files", MountPath: filesPath, ReadOnly: true}, {Name: "list", MountPath: listPath}}
	reader := patternsReader(image)
	reader.Name, reader.Args = listContainer, []string{listCommand}
	reader.VolumeMounts = []corev1.VolumeMount{{Name: "list", MountPath: listPath}}
	program.Containers = append(program.Containers, reader)
}

// podVersion is what the program's pod comes from.
func (s *sequencerObject) podVersion() string {
	if s.Spec.Files == nil {
		return digestOf(s.Spec.Image)
	}
	return digestOf([]any{s.Spec.Image, s.Spec.Files})
}

// watchList leaves the list in the termination message, waits for one that nobody has
// reported, and returns. The kubelet shows only the message of the last container that
// ended. So each one leaves the list as soon as it starts, for when the machine starts
// again or the watch fails.
func watchList(ctx context.Context, directory, to string, report func(string)) error {
	if _, err := leaveList(directory, to, func(string) {}); err != nil {
		return err
	}
	changed, err := changes.Start()
	if err != nil {
		return err
	}
	defer changed.Close()
	if err := changed.Add(directory); err != nil {
		return err
	}
	for {
		news, err := leaveList(directory, to, report)
		if err != nil {
			return err
		}
		if news != "" {
			return os.WriteFile(filepath.Join(directory, reportedFile), []byte(news), 0o644)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-changed.Changed():
		}
	}
}

// leaveList writes the list to the termination message, and returns its hash when no
// container ended for it yet.
func leaveList(directory, to string, report func(string)) (news string, err error) {
	body, err := readLimited(filepath.Join(directory, "sequencer.yaml"))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		body = []byte(err.Error()) // So that it's reported once.
	}
	sum := sha256.Sum256(body)
	// After a restart of the machine, the list is news again, because the restart can
	// lose the last message.
	boot, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	mark := hex.EncodeToString(sum[:]) + " " + string(boot)
	last, _ := os.ReadFile(filepath.Join(directory, reportedFile))
	if news = mark; string(last) == mark {
		news, report = "", func(string) {} // The log has it too.
	}
	return news, os.WriteFile(to, []byte(listMessage(body, err, report)), 0o644)
}

// listMessage packs the patterns into one line, and says in the next one which files
// can't play.
func listMessage(body []byte, err error, report func(string)) string {
	var list struct {
		Refused []struct{ File, Why string } `json:"refused"`
	}
	var patterns []pattern
	var skipped []string
	if err == nil {
		if patterns, skipped, err = parsePatterns(body); err == nil {
			err = yaml.Unmarshal(body, &list)
		}
	}
	if err != nil {
		report(fmt.Sprintf("reading %s/sequencer.yaml: %v", listPath, err))
		return refusedList + truncate(err.Error(), longestTermination/4)
	}
	for _, each := range skipped {
		report("leaving out a pattern: " + each)
	}
	var refusals []string
	for _, each := range list.Refused {
		refusals = append(refusals, each.File+": "+each.Why)
	}
	words := ""
	switch len(refusals) {
	case 0:
	case 1:
		words = "One file can't play: " + refusals[0]
	default:
		words = fmt.Sprintf("%d files can't play: %s", len(refusals), strings.Join(refusals, "; "))
	}
	words = truncate(words, longestRefusals)
	message, left := packInto(patterns, longestTermination-len(words)-1)
	if left < len(patterns) {
		report(fmt.Sprintf("leaving out the last %d patterns, because the list is too long for the pod's status", len(patterns)-left))
	}
	return message + "\n" + words
}

// A fileList is what the container list of a pod reported last.
type fileList struct {
	known    bool // false until it reported
	patterns []pattern
	refused  string // why nobody can read the list, or ""
	// unplayable says which files can't play, or is "".
	unplayable string
	// failing says that the container ends without a new list, or is "".
	failing string
}

func listOf(p *pod) (l fileList) {
	at := slices.IndexFunc(p.Status.ContainerStatuses, func(each corev1.ContainerStatus) bool { return each.Name == listContainer })
	if at < 0 {
		return l
	}
	each := p.Status.ContainerStatuses[at]
	for _, over := range []*corev1.ContainerStateTerminated{each.State.Terminated, each.LastTerminationState.Terminated} {
		if over == nil {
			continue
		}
		if over.ExitCode != 0 && restarting(each) {
			l.failing = fmt.Sprintf("The operator's own container %s of the pod %s/%s ended with the exit code %d, and the kubelet starts it again. Its log says why. The operator doesn't see files that change", listContainer, p.Namespace, p.Name, over.ExitCode)
		}
		// Its exit code can be anything, because it left the list when it started.
		if over.Message == "" {
			continue
		}
		l.known = true
		if why, is := strings.CutPrefix(over.Message, refusedList); is {
			l.refused = why
			return l
		}
		var list string
		list, l.unplayable, _ = strings.Cut(over.Message, "\n")
		l.patterns, _ = unpackPatterns(list)
		return l
	}
	return l
}

// filesTrouble adds to the trouble of a program what its files say. It leaves any
// trouble that comes before them, such as a missing connection. in is the clock's meter.
func (s *sequencerObject) filesTrouble(trouble *problem, l fileList, in meter) *problem {
	if s.Spec.Files == nil || trouble != nil && trouble.reason != reasonPatternNotFound && trouble.reason != reasonMeterNotPlayed {
		return trouble
	}
	switch {
	case !l.known && l.failing != "":
		return &problem{reasonContainerRestarting, l.failing}
	case !l.known:
		return &problem{reasonStarting, fmt.Sprintf("The program hasn't written the list of its files to %s/sequencer.yaml", listPath)}
	case len(l.patterns) == 0:
		trouble = &problem{reasonNothingToPlay, fmt.Sprintf("Nothing in %s can play", s.Spec.Files)}
	case s.Spec.Pattern == "" && firstThatFits(l.patterns, in) == "":
		first := l.patterns[0]
		trouble = &problem{reasonMeterNotPlayed, fmt.Sprintf("The clock is in %d/%d, and no file is. %q is in %d/%d", in.Beats, in.Unit, first.Name, first.Beats, first.Unit)}
	}
	if trouble != nil && l.unplayable != "" {
		trouble.message += ". " + l.unplayable
	}
	return trouble
}

// firstThatFits returns the name of the pattern that a program with files plays until
// somebody chooses one, or "".
func firstThatFits(patterns []pattern, in meter) string {
	for _, each := range patterns {
		if each.fits(in) {
			return each.Name
		}
	}
	return ""
}
