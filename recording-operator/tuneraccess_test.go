package main

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"

	rbacv1 "k8s.io/api/rbac/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

// applySoundAccess creates the role and the binding of the shipped manifests.
func (w *world) applySoundAccess(t *testing.T) {
	t.Helper()
	w.api.put(clusterRolesKind, readManifest[rbacv1.ClusterRole](t, "deploy/rbac.yaml", "kind: ClusterRole\nmetadata:\n  name: "+tunerRole))
	w.api.put(liveAccessKind, readManifest[rbacv1.ClusterRoleBinding](t, "deploy/rbac.yaml", "kind: ClusterRoleBinding\nmetadata:\n  name: "+tunerRole))
}

// offerFinder creates a Recorder with a chord finder for the vocal, and runs the operator.
func (w *world) offerFinder(t *testing.T, changes ...func(*recording.Recorder)) {
	t.Helper()
	w.applySoundAccess(t)
	w.offerScreen(t, append([]func(*recording.Recorder){findingChords("vocal")}, changes...)...)
}

func (w *world) heldRules(t *testing.T) []rbacv1.PolicyRule {
	t.Helper()
	return stored[clusterRole](t, w.api, clusterRolesKind, tunerRole).Rules
}

func (w *world) soundSubjects(t *testing.T) []rbacv1.Subject {
	t.Helper()
	return stored[clusterRoleBinding](t, w.api, liveAccessKind, tunerRole).Subjects
}

// expectHeard checks that the role lets its holders hear these Sources and
// do nothing else. A rule without a name would be about every Source.
func (w *world) expectHeard(t *testing.T, names ...string) {
	t.Helper()
	rules := w.heldRules(t)
	if len(names) == 0 {
		if len(rules) != 0 {
			t.Errorf("the role has the rules %+v, want none", rules)
		}
		return
	}
	if len(rules) != 1 || !slices.Equal(rules[0].Verbs, []string{"get"}) || !slices.Equal(rules[0].APIGroups, []string{"audio.liken.sh"}) ||
		!slices.Equal(rules[0].Resources, []string{"sources/audio"}) || !slices.Equal(rules[0].ResourceNames, names) {
		t.Errorf("the role has the rules %+v, want get on sources/audio for %q", rules, names)
	}
}

// hears changes the Sources in the status of a Studio.
func hears(names ...string) func(*studio.Studio) {
	return func(s *studio.Studio) {
		s.Status.Sources = nil
		for _, name := range names {
			s.Status.Sources = append(s.Status.Sources, studio.SourceStatus{Name: "entry", SelectedSource: studio.SelectedSource{Source: name}})
		}
	}
}

func TestAChordFinderHearsTheSourceOfItsStudio(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.offerFinder(t)
		w.expectHeard(t, sourceName)
		if got := w.soundSubjects(t); len(got) != 1 || got[0] != (rbacv1.Subject{Kind: "ServiceAccount", Name: recorderName + "-chords", Namespace: namespace}) {
			t.Errorf("the binding has the subjects %+v, want the account of the chord finder", got)
		}
		expectChords(t, w.recorder(t), conditions.True, reasonChordsReady, sourceName)
		expectNothingPruned(t, clone(w.recorder(t)))
		w.wait(time.Hour)
		if got := w.api.count("replace cluster"); got != 2 {
			t.Errorf("the operator wrote the role and the binding %d times, want once each", got)
		}

		w.api.edit(clusterRolesKind, tunerRole, func(r object) { r["rules"] = nil })
		w.wait(second)
		w.expectHeard(t, sourceName)

		w.api.edit(recordersKind, practiceKey, func(r object) { delete(r["spec"].(object), "chords") })
		w.wait(second)
		w.expectHeard(t)
		if got := w.soundSubjects(t); len(got) != 0 {
			t.Errorf("the binding still has the subjects %+v", got)
		}
		if _, found := conditions.Find(w.recorder(t).Status.Conditions, conditionChordsReady); found {
			t.Error("a Recorder without a chord finder has a ChordsReady condition")
		}
	})
}

// In RBAC, a rule without resourceNames is about every object. So the role
// must have no rule at all while no Studio has a Source, or the chord finders could
// hear every microphone of the cluster.
func TestWithoutASourceTheRoleHasNoRule(t *testing.T) {
	t.Parallel()
	if rules := soundRules(nil); len(rules) != 0 {
		t.Fatalf("the rules for no Source are %+v, want none", rules)
	}
	for name, change := range map[string]func(*studio.Studio){"no entry": hears(), "an entry whose mixer is off": hears("")} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.offerFinder(t)
				w.expectHeard(t, sourceName)
				w.api.put(studiosKind, practiceRoom(change))
				w.wait(second)
				w.expectHeard(t)
				expectChords(t, w.recorder(t), conditions.False, reasonNoSource, studioName)
				w.api.put(studiosKind, practiceRoom())
				w.wait(second)
				w.expectHeard(t, sourceName)
				expectChords(t, w.recorder(t), conditions.True, reasonChordsReady)
			})
		})
	}
}

func TestAChordFinderWithoutItsStudio(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.remove(studiosKind, namespace+"/"+studioName)
		w.offerFinder(t)
		w.expectHeard(t)
		expectChords(t, w.recorder(t), conditions.False, reasonNoSource, "no Studio named "+studioName)
	})
}

func TestTheChordFindersOfTheClusterShareOneRole(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(studiosKind, practiceRoom(hearsRack("b")))
		w.api.put(studiosKind, practiceRoom(hearsRack("a"), func(s *studio.Studio) { s.Metadata.Namespace = "garage" }))
		w.api.put(studiosKind, practiceRoom(hearsRack("d"), func(s *studio.Studio) { s.Metadata.Name = "attic" }))
		w.api.put(recordersKind, practice(findingChords("vocal"), func(r *recording.Recorder) { r.Metadata.Namespace, r.Metadata.UID = "garage", "" }))
		w.api.put(recordersKind, practice(func(r *recording.Recorder) {
			r.Metadata.Name, r.Metadata.UID, r.Spec.Studio = "unheard", "", "attic"
		}))
		w.offerFinder(t)
		w.expectHeard(t, "a", "b")
		if got := w.soundSubjects(t); len(got) != 2 || got[0].Namespace != "garage" || got[1].Namespace != namespace {
			t.Errorf("the binding has the subjects %+v, want the chord finders in garage and in %s", got, namespace)
		}
	})
}

// Whoever has the access can hear the room, so an account that somebody else
// made under the chord finder's name must not get it.
func TestOnlyTheChordFindersOwnAccountCanHear(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.put(accountsKind, object{"metadata": object{"name": recorderName + "-chords", "namespace": namespace}})
		w.offerFinder(t)
		w.expectHeard(t)
		if got := w.soundSubjects(t); len(got) != 0 {
			t.Errorf("the binding has the subjects %+v, want none for somebody else's account", got)
		}
		expectChords(t, w.recorder(t), conditions.False, reasonNameTaken, "ServiceAccount", recorderName+"-chords")
	})
}

func TestAChordFinderWithoutAScreenGetsNothing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.offerFinder(t, func(r *recording.Recorder) { r.Spec.Screen = nil })
		w.expectHeard(t)
		if _, found := conditions.Find(w.recorder(t).Status.Conditions, conditionChordsReady); found {
			t.Error("a Recorder without a screen has a ChordsReady condition")
		}
	})
}

// Somebody who updates only the image has the old manifests. Then the role
// and the binding are missing, and the operator may not look for them.
func TestAnOperatorWithoutTheAccessToSoundStillRecords(t *testing.T) {
	t.Parallel()
	cases := map[string]func(*testing.T, *world){
		"no permission": func(_ *testing.T, w *world) {
			w.api.forbidden[clusterRolesKind], w.api.forbidden[liveAccessKind] = true, true
		},
		"no role and no binding": func(*testing.T, *world) {},
		"no binding": func(t *testing.T, w *world) {
			w.applySoundAccess(t)
			w.api.remove(liveAccessKind, tunerRole)
		},
	}
	for name, prepare := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				prepare(t, w)
				w.offerScreen(t, findingChords("vocal"))
				expectChords(t, w.recorder(t), conditions.False, reasonAccessMissing, tunerRole, "manifests")
				w.api.put(recordingsKind, tuesdayPractice())
				w.wait(second)
				w.say(lineCapturing)
				expect(t, w.recording(t), conditionCapturing, conditions.True, reasonSavingAudio)

				w.api.change(func(a *fakeAPI) { clear(a.forbidden) })
				w.applySoundAccess(t)
				w.wait(2 * time.Minute)
				expectChords(t, w.recorder(t), conditions.True, reasonChordsReady)
			})
		})
	}
}

func TestARefusedAccessIsReported(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.protected[clusterRolesKind] = true
		w.offerFinder(t)
		expectChords(t, w.recorder(t), conditions.False, reasonAccessMissing, "not currently held")
		expectScreen(t, w.recorder(t), conditions.False, reasonScreenStarting)
		w.api.change(func(a *fakeAPI) { a.protected[clusterRolesKind] = false })
		w.wait(retryAfterError)
		expectChords(t, w.recorder(t), conditions.True, reasonChordsReady)
	})
}

// A new process knows nothing about the access until the watches answer,
// and must not call it missing before that.
func TestARestartPostsNoEventAboutTheChordFinder(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.offerFinder(t)
		before := len(w.api.recorded.List())
		w.restart(t)
		w.wait(time.Minute)
		if got := w.api.recorded.List()[before:]; len(got) != 0 {
			t.Errorf("the restart posted %+v, want no Event", got)
		}
		for _, event := range w.api.recorded.List() {
			if event.Reason == reasonAccessMissing {
				t.Errorf("an Event says that the access is missing: %s", event.Message)
			}
		}
	})
}

func TestTheRightsOfADeletedRecorderGo(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.offerFinder(t)
		w.wait(second)
		w.expectHeard(t, sourceName)
		w.api.remove(recordersKind, practiceKey)
		w.wait(second)
		w.expectHeard(t)
		if got := w.soundSubjects(t); len(got) != 0 {
			t.Errorf("the binding still has the subjects %+v", got)
		}
	})
}
