package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
)

func withFiles(files sequencerFiles) func(*world, *sequencerObject) {
	return func(_ *world, s *sequencerObject) { s.Spec.Files = &files }
}

var songs = sequencerFiles{ConfigMap: &configMapFiles{Name: "songs"}}

// setList says what the container list ended with, while the program runs on.
func (w *world) setList(message string) {
	status := runs(0, up, "")
	status.InitContainerStatuses = nil
	list := corev1.ContainerStatus{Name: listContainer, State: up}
	if message != "" {
		// After a few lists, the kubelet waits before it starts the container again.
		list.State = corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}
		list.RestartCount, list.LastTerminationState = 1, corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Message: message}}
	}
	status.ContainerStatuses = append(status.ContainerStatuses, list)
	w.setPodStatus("drums", status)
}

func TestTheFilesOfASequencerAreInItsPod(t *testing.T) {
	cases := []struct {
		name  string
		files sequencerFiles
		want  corev1.VolumeSource
	}{
		{"a ConfigMap", songs, corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: "songs"}, Optional: new(true)}}},
		{"a claim", sequencerFiles{PersistentVolumeClaim: &claimFiles{ClaimName: "nas"}}, corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "nas"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				pod := cast(t, withFiles(c.files)).pod(t, "drums").Spec
				if len(pod.InitContainers) != 0 || len(pod.Containers) != 2 || pod.Containers[1].Image != "midi-operator:1" || len(pod.Containers[1].Resources.Claims) != 0 {
					t.Errorf("the containers are %+v and %+v, want the program, and the operator's own without a MIDI port", pod.InitContainers, pod.Containers)
				}
				if got := pod.Volumes[0].VolumeSource; !reflect.DeepEqual(got, c.want) {
					t.Errorf("the files are %+v, want %+v", got, c.want)
				}
				if got := pod.Containers[0].VolumeMounts; len(got) != 2 || got[0].MountPath != "/files" || !got[0].ReadOnly || got[1].MountPath != "/list" {
					t.Errorf("the program mounts %+v, want the files to read, and a place for their list", got)
				}
			})
		})
	}
}

// An older release made the pods of these objects, and they play on.
func TestASequencerWithoutFilesKeepsItsPod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := cast(t, nil)
		if got, want := w.pod(t, "drums").Annotations[specAnnotation], digestOf("drums:1"); got != want {
			t.Errorf("the version of the pod is %s, want %s", got, want)
		}
		before := w.pod(t, "drums").UID
		w.respec(t, func(s *sequencerSpec) { s.Files = &songs })
		if w.pod(t, "drums").UID == before {
			t.Error("the pod has no files yet")
		}
	})
}

func TestTheFilesAreThePatterns(t *testing.T) {
	const ode = "patterns:\n  - { name: ode-to-joy, style: classical, program: 1, beats: 4, unit: 4 }\n"
	const broken = "refused:\n  - { file: song.mid, why: the file is cut off in the middle }\n"
	cases := []struct {
		name, list, pattern string
		status              conditions.Status
		reason              string
		words               []string
		patterns            int
	}{
		{"one plays", ode, "ode-to-joy", conditions.True, reasonCablesConnected, nil, 1},
		{"one of them can't", ode + broken, "ode-to-joy", conditions.True, reasonCablesConnected, []string{"One file can't play: song.mid: the file is cut off in the middle"}, 1},
		{"the chosen one can't", ode + broken, "song", conditions.False, reasonPatternNotFound, []string{`no pattern "song". It has ode-to-joy`, "song.mid: the file is cut off in the middle"}, 1},
		{"none of them can", "patterns:\n" + broken, "", conditions.False, reasonNothingToPlay, []string{`Nothing in the ConfigMap "songs" can play`, "song.mid: the file is cut off in the middle"}, 0},
		{"there are none", "patterns:\n", "", conditions.False, reasonNothingToPlay, []string{`Nothing in the ConfigMap "songs" can play`}, 0},
		{"none is in the clock's meter", "patterns:\n  - { name: minuet, program: 1, beats: 3, unit: 4 }\n", "", conditions.False, reasonMeterNotPlayed, []string{"4/4", "minuet"}, 1},
		{"a list that nobody can read", "patterns: [", "", conditions.False, reasonPatternsRefused, []string{"yaml"}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			directory, to := t.TempDir(), filepath.Join(t.TempDir(), "termination-log")
			must(t, os.WriteFile(filepath.Join(directory, "sequencer.yaml"), []byte(c.list), 0o644))
			must(t, watchList(t.Context(), directory, to, func(string) {}))
			message, err := os.ReadFile(to)
			must(t, err)
			synctest.Test(t, func(t *testing.T) {
				w := cast(t, func(w *world, s *sequencerObject) {
					w.edit(clocksPath, "band", func(object map[string]any) {
						object["status"] = clone(midiClockStatus{Node: stage, meter: meter{4, 4}})
					})
					s.Spec.Files, s.Spec.Pattern = &songs, c.pattern
				})
				w.mustPrepare(t, w.schedule(t, "drums"))
				w.setList(string(message))
				w.expectReady(t, c.status, c.reason, c.words...)
				if got := len(w.sequencer(t).Status.Patterns); got != c.patterns {
					t.Errorf("status.patterns has %d entries, want %d", got, c.patterns)
				}
			})
		})
	}
}

// The numbers of the last pod can be of other files. So the page keeps its list while
// the next pod starts, and nobody selects a file by those numbers.
func TestAFileIsSelectedOnlyByTheListOfThisPod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := cast(t, func(w *world, s *sequencerObject) {
			s.Spec.Files, s.Spec.Pattern, s.Status.Patterns = &songs, "minuet", []pattern{{Name: "minuet", Program: 6}}
		})
		w.mustPrepare(t, w.schedule(t, "drums"))
		w.setList("")
		w.expectReady(t, conditions.False, reasonStarting, "/list/sequencer.yaml")
		if got := w.sequencer(t).Status.Patterns; len(got) != 1 {
			t.Errorf("the patterns are %+v, want the last ones", got)
		}
		e := w.startEngine(t)
		e.play(2)
		w.expectSelected(t)
		message, _ := packPatterns([]pattern{{Name: "minuet", Program: 2}})
		w.setList(message)
		w.expectReady(t, conditions.True, reasonCablesConnected)
		w.expectSelected(t, "send c901 44:0")
	})
}

// expectSelected compares the Program Changes since the last call.
func (w *world) expectSelected(t *testing.T, want ...string) {
	t.Helper()
	settle()
	var got []string
	for _, each := range w.router.take() {
		if strings.HasPrefix(each, "send c9") && !slices.Contains(got, each) {
			got = append(got, each)
		}
	}
	expectSame(t, "the selected patterns", got, want)
}

// The page shows the name before anybody has chosen one.
func TestTheStatusNamesTheFileThatPlaysWithoutAChoice(t *testing.T) {
	files := []pattern{{Name: "minuet", Program: 1, meter: meter{3, 4}}, {Name: "ode-to-joy", Program: 2, meter: meter{4, 4}}, {Name: "riff", Program: 3, meter: meter{4, 4}}}
	cases := []struct {
		name, chosen string
		files        *sequencerFiles
		clock        meter
		want         string
	}{
		{"the first that fits", "", &songs, meter{4, 4}, "ode-to-joy"},
		{"another meter", "", &songs, meter{3, 4}, "minuet"},
		{"none fits", "", &songs, meter{7, 8}, ""},
		{"a clock that never ran", "", &songs, meter{}, "minuet"},
		{"somebody chose", "riff", &songs, meter{4, 4}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := cast(t, func(w *world, s *sequencerObject) {
					w.edit(clocksPath, "band", func(object map[string]any) { object["status"] = clone(midiClockStatus{Node: stage, meter: c.clock}) })
					s.Spec.Files, s.Spec.Pattern = c.files, c.chosen
				})
				w.mustPrepare(t, w.schedule(t, "drums"))
				message, _ := packPatterns(files)
				w.setList(message)
				settle()
				if got := w.sequencer(t).Status.Pattern; got != c.want {
					t.Errorf("status.pattern is %q, want %q", got, c.want)
				}
			})
		})
	}
}

// list's own end says how the list got lost, or that it never comes.
func TestAContainerListThatEndsBadly(t *testing.T) {
	message, _ := packPatterns([]pattern{{Name: "riff", Program: 1}})
	waits := corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}
	cases := []struct {
		name   string
		state  corev1.ContainerState
		last   corev1.ContainerStateTerminated
		status conditions.Status
		reason string
		word   string
	}{
		// The machine started again, and the container wrote its message before that.
		{"the machine started again", up, corev1.ContainerStateTerminated{ExitCode: 255, Reason: "Unknown", Message: message}, conditions.True, reasonCablesConnected, ""},
		{"it fails before the first list", waits, corev1.ContainerStateTerminated{ExitCode: 1, Reason: "Error"}, conditions.False, reasonContainerRestarting, "container list"},
		{"it fails later", waits, corev1.ContainerStateTerminated{ExitCode: 1, Reason: "Error", Message: message}, conditions.True, reasonCablesConnected, "container list"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := cast(t, withFiles(songs))
				w.mustPrepare(t, w.schedule(t, "drums"))
				status := runs(0, up, "")
				status.InitContainerStatuses = nil
				status.ContainerStatuses = append(status.ContainerStatuses, corev1.ContainerStatus{
					Name: listContainer, RestartCount: 9, State: c.state, LastTerminationState: corev1.ContainerState{Terminated: &c.last},
				})
				w.setPodStatus("drums", status)
				w.expectReady(t, c.status, c.reason, c.word)
			})
		})
	}
}

// The container list ends once for each new list. The kubelet starts it again.
func TestTheListIsReportedOnceForEachChange(t *testing.T) {
	directory, to := t.TempDir(), filepath.Join(t.TempDir(), "termination-log")
	report := func(string) {}
	reported := func(ctx context.Context) string {
		_ = os.Remove(to)
		must(t, watchList(ctx, directory, to, report))
		message, err := os.ReadFile(to)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		list, _, _ := strings.Cut(string(message), "\n")
		patterns, err := unpackPatterns(list)
		must(t, err)
		var names []string
		for _, each := range patterns {
			names = append(names, each.Name)
		}
		return strings.Join(names, " ")
	}
	write := func(list string) {
		next := filepath.Join(directory, "sequencer.yaml.next")
		must(t, os.WriteFile(next, []byte(list), 0o644))
		must(t, os.Rename(next, filepath.Join(directory, "sequencer.yaml")))
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	time.AfterFunc(20*time.Millisecond, func() { write("patterns:\n  - { name: one, program: 1 }\n") })
	if got := reported(ctx); got != "one" {
		t.Errorf("the first list is %q", got)
	}
	time.AfterFunc(20*time.Millisecond, func() { write("patterns:\n  - { name: one, program: 1 }\n  - { name: two, program: 2 }\n") })
	if got := reported(ctx); got != "one two" {
		t.Errorf("the second list is %q", got)
	}
	over, end := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer end()
	// The kubelet keeps only the message of the last container. So each one leaves the
	// list, however it ends, and waits for the next.
	if got := reported(over); got != "one two" || over.Err() == nil {
		t.Errorf("the container ended with %q, %v, want it to wait and leave the last list", got, over.Err())
	}
	// A restart of the machine can lose the message of the last container.
	marked := filepath.Join(directory, reportedFile)
	mark, err := os.ReadFile(marked)
	must(t, err)
	hash, _, _ := strings.Cut(string(mark), " ")
	must(t, os.WriteFile(marked, []byte(hash+" another-boot\n"), 0o644))
	if got := reported(ctx); got != "one two" || ctx.Err() != nil {
		t.Errorf("after a restart of the machine, the list is %q, %v, want it again", got, ctx.Err())
	}
}

// A clock of its own says in its spec what the next start plays.
func TestTheFileOfAClockThatStandsIsInTheMeterOfItsNextStart(t *testing.T) {
	files := []pattern{{Name: "ode-to-joy", Program: 1, meter: meter{4, 4}}, {Name: "minuet", Program: 2, meter: meter{3, 4}}}
	cases := []struct {
		name    string
		spec    *internalClock
		running bool
		want    string
	}{
		{"it stands", &internalClock{QuarterNotesPerMinute: 100, meter: meter{3, 4}}, false, "minuet"},
		{"it runs until the next bar", &internalClock{QuarterNotesPerMinute: 100, meter: meter{3, 4}, Running: true}, true, "ode-to-joy"},
		{"another program sends it", nil, false, "ode-to-joy"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			clock := midiClock{Spec: midiClockSpec{Internal: c.spec}, Status: midiClockStatus{Running: c.running, meter: meter{4, 4}}}
			if got := firstThatFits(files, clock.nextMeter()); got != c.want {
				t.Errorf("%s plays, want %s", got, c.want)
			}
		})
	}
	synctest.Test(t, func(t *testing.T) {
		w := cast(t, func(w *world, s *sequencerObject) {
			w.edit(clocksPath, "band", func(object map[string]any) {
				object["spec"] = clone(midiClockSpec{Internal: cases[0].spec})
				object["status"] = clone(midiClockStatus{Node: stage, meter: meter{4, 4}})
			})
			s.Spec.Files = &songs
		})
		w.mustPrepare(t, w.schedule(t, "drums"))
		message, _ := packPatterns(files)
		w.setList(message)
		settle()
		if got := w.sequencer(t).Status.Pattern; got != "minuet" {
			t.Errorf("status.pattern is %q, want the file of the next start", got)
		}
	})
}
