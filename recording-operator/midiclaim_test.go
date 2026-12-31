package main

import (
	"encoding/json"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const (
	keysSelector = `device.attributes["midi.liken.sh"].vendor == "09e8" && device.attributes["midi.liken.sh"].direction == "Source"`
	outSelector  = `device.attributes["midi.liken.sh"].vendor == "1397" && device.attributes["midi.liken.sh"].direction == "Source"`

	secondOutSelector = `device.attributes["midi.liken.sh"].vendor == "4321" && device.attributes["midi.liken.sh"].direction == "Source"`

	notesSaved = `{"capturing":true,"startedAt":"2026-12-22T00:15:02.12Z","frames":48128,"sampleRate":48000,"gaps":0,"gapFrames":0,"notes":{"synth":{"capturing":true,"count":12,"lost":0}}}`
)

// withSynth adds a synthesizer to the practice room, whose keyboard and
// whose own MIDI OUT are there.
func withSynth(s *studio.Studio) {
	s.Spec.Instruments = []studio.Instrument{{
		Name: "synth", Synthesizer: "jv-2080", Returns: []string{"overheads"},
		PlayedFrom: []studio.PlayedFrom{{Name: "keys", PortSelector: studio.PortSelector{Class: studio.DefaultPortClass, Selector: keysSelector}}},
	}}
	s.Status.Instruments = []studio.InstrumentStatus{{
		Name: "synth", Synthesizer: "jv-2080",
		Ports: []studio.InstrumentPort{
			{Name: "keys", Role: studio.RolePlayedFrom, Class: studio.DefaultPortClass, Selector: keysSelector, MidiPort: "node-1-keys", Node: "node-1"},
			{Name: "in", Role: studio.RoleIn, Class: studio.DefaultPortClass, Selector: "x", MidiPort: "node-1-in", Node: "node-1"},
			{Name: "out", Role: studio.RoleOut, Class: studio.DefaultPortClass, Selector: outSelector, MidiPort: "node-1-out", Node: "node-1"},
		},
		Returns: []studio.InstrumentReturn{{Channel: "overhead-left", Source: "rack", Number: 3}, {Channel: "overhead-right", Source: "rack", Number: 4}},
	}}
	s.Status.Conditions = append(s.Status.Conditions, conditions.Condition{Type: studio.ConditionInstrumentsReady, Status: conditions.True, ObservedGeneration: 1, Reason: "PortsReady"})
}

// without takes a port away, as studio-operator reports it.
func without(port string) func(*studio.Studio) {
	return func(s *studio.Studio) {
		for index := range s.Status.Instruments[0].Ports {
			if held := &s.Status.Instruments[0].Ports[index]; held.Name == port {
				held.MidiPort, held.Node = "", ""
			}
		}
	}
}

// addSynth puts the synthesizer into the cluster.
func (w *world) addSynth(changes ...func(*studio.Studio)) {
	w.api.put(studiosKind, practiceRoom(append([]func(*studio.Studio){withSynth}, changes...)...))
	w.api.put(synthesizersKind, harborSet())
	w.api.change(func(*fakeAPI) { w.cluster.ports[keysSelector], w.cluster.ports[outSelector] = true, true })
}

// harborSet is a Synthesizer that plays two parts.
func harborSet() object {
	return object{
		"metadata": object{"name": "jv-2080"},
		"status": object{
			"mode": "Performance", "selection": object{"group": "USER", "number": 1, "name": "Harbor Set"},
			"parts": []any{
				object{"number": 1, "channel": 1, "patch": object{"group": "PR-A", "number": 3, "name": "Warm Piano"}, "level": 100, "pan": -15, "output": "Mix"},
				object{"number": 10, "channel": 10, "rhythmSet": object{"group": "USER", "number": 1, "name": "Room Kit"}, "level": 110, "pan": 0, "output": "Mix"},
			},
			"conditions": []any{object{"type": "Reachable", "status": "True", "reason": "Answers"}},
		},
	}
}

func (w *world) midiRequests(t *testing.T) []string {
	t.Helper()
	return claimedRequests(new(stored[pod](t, w.api, podsKind, recorderKey)))
}

// recorderFile returns the session file that the recorder's pod mounts.
func (w *world) recorderFile(t *testing.T) string {
	t.Helper()
	running := stored[pod](t, w.api, podsKind, recorderKey)
	return stored[struct{ Data map[string]string }](t, w.api, configMapsKind, namespace+"/"+running.Spec.Volumes[0].ConfigMap.Name).Data[sessionKey]
}

func TestTheRecorderGetsThePortsOfAnInstrument(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.addSynth()
		w.arm(t)
		w.recorders.sayText(notesSaved)
		w.wait(second)
		if got := w.midiRequests(t); !slices.Equal(got, []string{"keys", "out"}) {
			t.Errorf("the pod has the MIDI requests %q, want keys and out", got)
		}
		file := w.recorderFile(t)
		for _, words := range []string{`"device": "MIDI_DEVICE_KEYS"`, `"role": "playedFrom"`, `"device": "MIDI_DEVICE_OUT"`, `"role": "out"`, `"patch": "Room Kit"`, `"overhead-right"`} {
			if !strings.Contains(file, words) {
				t.Errorf("the session file has no %s:\n%s", words, file)
			}
		}
		r := w.recording(t)
		expect(t, r, conditionNotesCaptured, conditions.True, reasonSavingNotes, "keys of synth", "out of synth")
		expect(t, r, conditionCapturing, conditions.True, reasonSavingAudio)
		if got := r.Status.Snapshot.Instruments; len(got) != 1 || !slices.Equal(got[0].Returns, []string{"overhead-left", "overhead-right"}) || len(got[0].Parts) != 2 {
			t.Errorf("the snapshot has the instruments %+v, want the synth with two returns and two parts", got)
		}
		expectNothingPruned(t, clone(r))

		w.disarm()
		w.cluster.finishJob(archiveKey, jobRun{message: strings.Replace(readTestdata(t, "report-notes.json"), `,{"instrument":"sampler","count":0,"lost":0,"reason":"Missing","message":"no recorder saved any notes"}`, "", 1)})
		w.wait(second)
		expect(t, w.recording(t), conditionArchived, conditions.True, reasonFilesVerified)
		expect(t, w.recording(t), conditionNotesCaptured, conditions.False, reasonNotesLost, "synth.mid with 5210 notes")
		if got := len(w.session(t).Instruments); got != 1 {
			t.Errorf("the archive's session file has %d instruments, want 1", got)
		}
		w.api.mu.Lock()
		defer w.api.mu.Unlock()
		if left := len(w.api.objects[claimsKind]); left != 0 {
			t.Errorf("%d claims are left after the session, want none", left)
		}
	})
}

// In Patch mode, a Synthesizer lists no parts.
func TestTheSessionFileNamesTheOnePatchOfAnInstrument(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.addSynth()
		w.api.edit(synthesizersKind, "jv-2080", func(s object) {
			status := s["status"].(object)
			status["mode"], status["parts"] = "Patch", nil
			status["selection"] = object{"group": "PR-A", "number": 3, "name": "Warm Piano", "channel": 2}
		})
		w.arm(t)
		held := w.recording(t).Status.Snapshot.Instruments
		want := []recording.Part{{Number: 1, Channel: 2, Patch: "Warm Piano"}}
		if len(held) != 1 || !slices.Equal(held[0].Parts, want) || !strings.Contains(w.recorderFile(t), `"patch": "Warm Piano"`) {
			t.Errorf("the snapshot has %+v, want one instrument with %+v, also in the session file:\n%s", held, want, w.recorderFile(t))
		}
	})
}

// addSecondSynth adds a rack that the same keyboard plays, with an output
// of its own.
func addSecondSynth(s *studio.Studio) {
	spec, status := s.Spec.Instruments[0], s.Status.Instruments[0]
	spec.Name, spec.Synthesizer = "organ", "rack-two"
	status.Name, status.Synthesizer = spec.Name, spec.Synthesizer
	status.Ports = slices.Clone(status.Ports)
	status.Ports[2].MidiPort, status.Ports[2].Selector = "node-1-out-2", secondOutSelector
	s.Spec.Instruments = append(s.Spec.Instruments, spec)
	s.Status.Instruments = append(s.Status.Instruments, status)
}

// A machine has four virtual cables. A second one for the same keyboard
// could be the one that is missing, and then the session has no notes.
func TestTwoInstrumentsOfASessionShareTheirKeyboard(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.addSynth(addSecondSynth)
		w.api.change(func(*fakeAPI) { w.cluster.ports[secondOutSelector] = true })
		w.arm(t)
		w.recorders.sayText(strings.Replace(notesSaved, `"notes":{`, `"notes":{"organ":{"capturing":true,"count":12,"lost":0},`, 1))
		w.wait(second)
		if got := w.midiRequests(t); !slices.Equal(got, []string{"keys", "out", "out2"}) {
			t.Errorf("the pod has the MIDI requests %q, want one for the keyboard and one for each output", got)
		}
		var file sessionFile
		if err := json.Unmarshal([]byte(w.recorderFile(t)), &file); err != nil {
			t.Fatal(err)
		}
		var devices []string
		for _, instrument := range file.Instruments {
			for _, port := range instrument.Ports {
				devices = append(devices, instrument.Name+" "+port.Device)
			}
		}
		if want := []string{"synth MIDI_DEVICE_KEYS", "synth MIDI_DEVICE_OUT", "organ MIDI_DEVICE_KEYS", "organ MIDI_DEVICE_OUT2"}; !slices.Equal(devices, want) {
			t.Errorf("the session file has the devices %q, want %q", devices, want)
		}
		expect(t, w.recording(t), conditionNotesCaptured, conditions.True, reasonSavingNotes, "keys of organ, keys of synth, out of organ, out of synth")
	})
}

// Without the keyboard, both instruments miss it.
func TestTwoInstrumentsMissTheirKeyboard(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.addSynth(addSecondSynth, without("keys"), func(s *studio.Studio) {
			s.Status.Instruments[1].Ports[0].MidiPort, s.Status.Instruments[1].Ports[0].Node = "", ""
		})
		w.api.change(func(*fakeAPI) { w.cluster.ports[secondOutSelector] = true })
		w.recorders.sayText(notesSaved)
		w.arm(t)
		w.wait(second)
		expect(t, w.recording(t), conditionNotesCaptured, conditions.False, reasonPortsMissing, "started: keys of organ, keys of synth")
	})
}

// The report says what became of the notes, and the audio is archived in
// every case.
func TestWhatTheArchiveSaysAboutTheNotes(t *testing.T) {
	t.Parallel()
	r := new(tuesdayPractice())
	r.Status.Conditions = []conditions.Condition{notesCaptured(conditions.True, waiting{reasonSavingNotes, ""})}
	cases := []struct {
		name   string
		report []archivedNotes
		status conditions.Status
		reason string
		words  string
	}{
		{"every note", []archivedNotes{{Instrument: "synth", Count: 1}}, conditions.True, reasonSavingNotes, "synth.mid with 1 note"},
		{"a gap", []archivedNotes{{Instrument: "synth", Count: 7, Lost: 1}}, conditions.False, reasonNotesLost, "synth.mid with 7 notes"},
		{"no file", []archivedNotes{{Instrument: "synth", Reason: reasonMissing, Message: "no recorder saved any notes"}}, conditions.False, reasonMissing, "no recorder saved any notes"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			expect(t, recording.Recording{Status: recording.Status{Conditions: notesAfter(r, c.report)}}, conditionNotesCaptured, c.status, c.reason, c.words)
		})
	}
	r.Status.Conditions[0].Status = conditions.False
	if got := notesAfter(r, cases[0].report); got != nil {
		t.Errorf("the archive replaces the fault with %+v, want it to stay", got)
	}
}

// The recorder refuses a session file with one wrong field, and then
// nothing is recorded.
func TestTheSessionFileHasNothingThatTheRecorderRefuses(t *testing.T) {
	t.Parallel()
	ports := practicePorts()
	twice := ports[1]
	twice.Name = "keys"
	instruments := []recording.Instrument{
		{Name: "synth", Ports: append(ports, twice), Parts: []recording.Part{{Number: 1, Channel: 0, Patch: "Off"}, {Number: 2, Channel: 17, Patch: "Off"}, {Number: 3, Channel: 16, Patch: "On"}}},
		{Name: "synth", Ports: ports},
		{Name: "../synth", Ports: ports},
		{Name: "silent"},
	}
	file := sessionFile{}.with(instruments, append(ports, twice))
	if len(file.Instruments) != 1 || len(file.Instruments[0].Ports) != 2 || len(file.Instruments[0].Parts) != 1 {
		t.Errorf("the file has %+v, want one synth with two ports and one part", file.Instruments)
	}
}

// A Studio without instruments gives the same objects as before.
func TestASessionWithoutInstrumentsSaysNothingAboutNotes(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.record(t)
		if _, found := conditions.Find(w.recording(t).Status.Conditions, conditionNotesCaptured); found {
			t.Error("the Recording has the condition NotesCaptured, want none")
		}
		if file := w.recorderFile(t); strings.Contains(file, "instruments") {
			t.Errorf("the session file has instruments:\n%s", file)
		}
	})
}

// The audio starts in every one of these cases. The time is the longest that
// a person waits for it.
func TestTheAudioNeverWaitsForMIDI(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		before func(*world)
		within time.Duration
		// requests are the ports of the pod that records.
		requests []string
		reason   string
		words    string
	}{
		{"the keyboard is unplugged", func(w *world) { w.addSynth(without("keys")) }, 0, []string{"out"}, reasonPortsMissing, "keys of synth"},
		{"no port is there", func(w *world) { w.addSynth(without("keys"), without("out")) }, 0, nil, reasonNoPorts, "keys of synth, out of synth"},
		{"the keyboard is on another machine", func(w *world) {
			w.addSynth(func(s *studio.Studio) { s.Status.Instruments[0].Ports[0].Node = "node-2" })
		}, 0, []string{"out"}, reasonPortsMissing, "keys of synth"},
		{"midi-operator isn't installed", func(w *world) {
			w.addSynth(func(s *studio.Studio) { s.Status.Instruments[0].Ports = nil })
			w.api.missing[synthesizersKind] = true
		}, 0, nil, reasonNoPorts, "InstrumentsReady"},
		{"studio-operator hasn't looked at the instruments", func(w *world) {
			w.addSynth(func(s *studio.Studio) { s.Status.Conditions = s.Status.Conditions[:1] })
		}, 0, nil, reasonNoPorts, "InstrumentsReady"},
		{"the operator can't read Synthesizers", func(w *world) {
			w.addSynth()
			w.api.forbidden[synthesizersKind] = true
		}, 0, []string{"keys", "out"}, reasonSavingNotes, ""},
		{"the API server doesn't answer about Synthesizers", func(w *world) {
			w.addSynth()
			w.api.unanswered[synthesizersKind] = true
		}, soundNamesPatience, []string{"keys", "out"}, reasonSavingNotes, ""},
		{"somebody else has a claim of that name", func(w *world) {
			w.addSynth()
			ports := practicePorts()
			held := newMIDIClaim(new(tuesdayPractice()), ports, []string{"node-1-keys", "node-1-out"})
			held.OwnerReferences = nil
			w.api.put(claimsKind, held)
		}, 0, nil, reasonNoPorts, "keys of synth"},
		{"the port left after the Studio's status", func(w *world) {
			w.addSynth()
			w.cluster.ports[keysSelector] = false
		}, midiPatience, nil, reasonPortsNotReady, "cannot allocate all claims"},
		{"no virtual cable is free", func(w *world) {
			w.addSynth()
			w.cluster.unprepared = true
		}, midiPatience, nil, reasonPortsNotReady, "virtual cable"},
		{"the kubelet can't take the pod down either", func(w *world) {
			w.addSynth()
			w.cluster.unprepared, w.cluster.lingers[recorderKey] = true, true
		}, midiPatience, nil, reasonPortsNotReady, "virtual cable"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				c.before(w)
				w.recorders.sayText(notesSaved)
				w.arm(t)
				w.wait(c.within + second)
				r := w.recording(t)
				expect(t, r, conditionCapturing, conditions.True, reasonSavingAudio)
				if got := w.midiRequests(t); !slices.Equal(got, c.requests) {
					t.Errorf("the pod has the MIDI requests %q, want %q", got, c.requests)
				}
				status := conditions.False
				if c.reason == reasonSavingNotes {
					status = conditions.True
				}
				expect(t, r, conditionNotesCaptured, status, c.reason, c.words)
				w.wait(time.Hour)
				if got := w.api.count("create pods"); got > 2 {
					t.Errorf("the operator created %d pods, want at most one more", got)
				}
			})
		})
	}
}

// practicePorts returns the ports of withSynth as a snapshot has them.
func practicePorts() []recording.Port {
	return []recording.Port{
		{Name: "keys", Role: "PlayedFrom", Request: "keys", Class: studio.DefaultPortClass, Selector: keysSelector},
		{Name: "out", Role: "Out", Request: "out", Class: studio.DefaultPortClass, Selector: outSelector},
	}
}

// Every change of a port during the session, and a new process of the
// operator, leave the pod as it is.
func TestARecorderIsNeverReplacedForMIDI(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.addSynth(without("keys"))
		w.arm(t)
		w.recorders.sayText(notesSaved)
		w.wait(second)
		w.addSynth()
		w.wait(time.Hour)
		w.addSynth(without("keys"), without("out"))
		w.wait(time.Hour)
		w.recorders.sayText(strings.Replace(notesSaved, `"capturing":true,"count"`, `"capturing":false,"reason":"PortMissing","message":"The port out is gone","count"`, 1))
		w.wait(second)
		expect(t, w.recording(t), conditionNotesCaptured, conditions.False, "PortMissing", "The port out is gone")
		expect(t, w.recording(t), conditionCapturing, conditions.True, reasonSavingAudio)
		w.restart(t)
		w.wait(time.Hour)
		if created, deleted := w.api.count("create pods"), w.api.count("delete pods"); created != 1 || deleted != 0 {
			t.Errorf("the operator created %d pods and deleted %d, want one and none", created, deleted)
		}
	})
}

// The claim of the first pod keeps the device that it got. A pod that waits for a device that
// is gone costs the session midiPatience of its audio, and then its notes.
func TestTheNextPodOfASessionGetsTheOtherKeyboard(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.addSynth()
		w.record(t)
		claimOf := func() string {
			return *stored[pod](t, w.api, podsKind, recorderKey).Spec.ResourceClaims[1].ResourceClaimName
		}
		before := claimOf()
		w.api.put(studiosKind, practiceRoom(withSynth, movedKeys))
		w.wait(second)
		if claimOf() != before {
			t.Error("the session's recorder was replaced for its MIDI ports")
		}
		w.kubeletEnds("Failed", "Terminated", "Pod was terminated in response to imminent node shutdown.")
		w.wait(time.Minute)
		if after := claimOf(); after == before {
			t.Errorf("the next pod has the claim %s again, whose device is the old keyboard", after)
		}
	})
}

// While the mixer is off, no pod can start, and one without MIDI would only
// lose the notes.
func TestAPodThatWaitsForTheMixerKeepsItsPorts(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.addSynth()
		w.arm(t)
		w.api.put(sourcesKind, readySource(func(s *audioSource) { s.Status.Conditions[0].Status = conditions.False }))
		w.cluster.unplugged = true
		w.api.remove(podsKind, recorderKey)
		w.wait(time.Hour)
		if got := w.midiRequests(t); len(got) != 2 {
			t.Errorf("the pod has the MIDI requests %q, want both", got)
		}
	})
}

// After one pod that couldn't start, the session has no second try, also
// with a new process of the operator. It would delay the audio again.
func TestASessionThatGaveUpOnMIDIStaysWithoutIt(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.addSynth()
		w.cluster.unprepared = true
		w.arm(t)
		w.wait(midiPatience + second)
		w.api.change(func(*fakeAPI) { w.cluster.unprepared = false })
		w.restart(t)
		w.api.remove(podsKind, recorderKey)
		w.wait(second)
		if got := w.midiRequests(t); len(got) != 0 {
			t.Errorf("the pod has the MIDI requests %q, want none", got)
		}
		expect(t, w.recording(t), conditionNotesCaptured, conditions.False, reasonPortsNotReady)
	})
}

// The image can take minutes, and the claims are ready by then.
func TestAPodThatPullsItsImageKeepsItsPorts(t *testing.T) {
	t.Parallel()
	r := new(tuesdayPractice(func(r *recording.Recording) { r.Status.Snapshot = &recording.Snapshot{Source: sourceName} }))
	c := &cluster{sources: map[string]audioSource{sourceName: readySource()}}
	base := func(ready, reason string) *pod {
		state := object{"waiting": object{"reason": reason, "message": "no such device"}}
		if reason == "" {
			state = object{}
		}
		p := newRecorderPod(r, testImage, "session", "claim", practicePorts())
		p.Spec.NodeName = "node-1"
		return new(convert[pod](t, merged(clone(p), object{"status": object{
			"conditions":        []any{object{"type": "PodScheduled", "status": "True"}, object{"type": "PodReadyToStartContainers", "status": ready}},
			"containerStatuses": []any{object{"name": recorderContainer, "state": state}},
		}})))
	}
	cases := []struct {
		name, ready, reason string
		stuck               bool
	}{
		{"pulls the image", "True", "ContainerCreating", false},
		{"can't pull the image", "True", "ImagePullBackOff", false},
		{"the recorder keeps ending", "True", "CrashLoopBackOff", false},
		{"the kubelet doesn't answer", "False", "", false},
		{"waits for a claim", "False", "ContainerCreating", true},
		{"lost its device", "True", "CreateContainerError", true},
	}
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			if got := (&operator{}).stuckOnMIDI(r, c, base(each.ready, each.reason)); (got != "") != each.stuck {
				t.Errorf("the pod is stuck on MIDI because of %q, want stuck to be %v", got, each.stuck)
			}
		})
	}
}

// A session can have two keyboards that the Studio calls keys, one for each
// instrument.
func TestEachPortHasARequestOfItsOwn(t *testing.T) {
	t.Parallel()
	names := requestNames{}
	var got []string
	for _, port := range []string{"keys", "keys", "Keys", "keys-2", "Grand Piano (left)", "", strings.Repeat("k", 80)} {
		got = append(got, names.next(port))
	}
	want := []string{"keys", "keys2", "keys3", "keys22", "grand-piano-left", "port"}
	if !slices.Equal(got[:6], want) || len(got[6]) > 50 {
		t.Errorf("the requests are %q, want %q", got, want)
	}
	if got := deviceVariable("grand-piano-left"); got != "MIDI_DEVICE_GRAND_PIANO_LEFT" {
		t.Errorf("the variable is %s, want MIDI_DEVICE_GRAND_PIANO_LEFT", got)
	}
}

// midi-operator's driver also sets <variable>_1, _2 and so on for the devices
// of a request. A request whose own variable is one of these would get the
// device of another port, or give its own away.
func TestNoRequestHasTheVariableOfAnother(t *testing.T) {
	t.Parallel()
	numbered := regexp.MustCompile(`_[0-9]+$`)
	for _, ports := range [][]string{
		{"keys-1", "keys"}, {"keys", "keys-1"}, {"keys", "keys", "keys-2"}, {"keys-1-2", "keys-1", "keys 1"}, {"1", "2"}, {"-1", "keys-1-"},
	} {
		names, seen := requestNames{}, map[string]bool{}
		for _, port := range ports {
			request := names.next(port)
			variable := deviceVariable(request)
			if numbered.MatchString(strings.TrimPrefix(variable, "MIDI_DEVICE_")) || seen[variable] || !dnsLabel.MatchString(request) {
				t.Errorf("of the ports %q, %q has the variable %s, want one that no other request can have", ports, port, variable)
			}
			seen[variable] = true
		}
	}
}

// Both programs read the examples of recorder/testdata.
func TestTheExamplesWithNotes(t *testing.T) {
	t.Parallel()
	text := readTestdata(t, "session-instruments.json")
	var file sessionFile
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil {
		t.Fatalf("decoding the session file: %v", err)
	}
	var want map[string]any
	_ = json.Unmarshal([]byte(text), &want)
	if got := map[string]any(clone(file)); !reflect.DeepEqual(got, want) {
		t.Errorf("the operator writes the example as %v, want %v", got, want)
	}

	r := new(tuesdayPractice())
	r.Status.Snapshot = &recording.Snapshot{Instruments: []recording.Instrument{{Name: "synth", Ports: practicePorts()}}}
	reasons := []string{}
	for line := range strings.Lines(readTestdata(t, "state-notes.jsonl")) {
		var state recorderState
		if err := json.Unmarshal([]byte(line), &state); err != nil {
			t.Fatalf("decoding a state: %v", err)
		}
		heard := reading{state: &state, claimed: []string{"keys", "out"}}
		for _, condition := range notesNow(r, capturing(conditions.True, waiting{reasonSavingAudio, ""}), heard) {
			reasons = append(reasons, condition.Reason)
		}
	}
	if want := []string{reasonNotesPending, reasonSavingNotes, "PortMissing"}; !slices.Equal(reasons, want) {
		t.Errorf("the conditions have the reasons %q, want %q", reasons, want)
	}
}
