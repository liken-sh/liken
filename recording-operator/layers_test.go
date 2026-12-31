package main

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const (
	playerKey     = practiceKey + "-player"
	layersRoleKey = practiceKey + "-layers"
	archiveClaim  = "recordings"
)

// applyMuteAccess creates the role and the binding of the shipped manifests.
func (w *world) applyMuteAccess(t *testing.T) {
	t.Helper()
	w.api.put(clusterRolesKind, readManifest[rbacv1.ClusterRole](t, "deploy/rbac.yaml", "kind: ClusterRole\nmetadata:\n  name: "+muteRole))
	w.api.put(liveAccessKind, readManifest[rbacv1.ClusterRoleBinding](t, "deploy/rbac.yaml", "kind: ClusterRoleBinding\nmetadata:\n  name: "+muteRole))
}

// startPod creates the pod that the Deployment controller would, on the node of
// the mixer.
func (w *world) startPod(t *testing.T, key, container string) {
	t.Helper()
	template := stored[deployment](t, w.api, deploymentsKind, key).Spec.Template
	spec, status := clone(template.Spec), running(addressOf(key+"-0"))
	spec["nodeName"] = "node-1"
	status["containerStatuses"].([]any)[0].(object)["name"] = container
	name := strings.TrimPrefix(key, namespace+"/") + "-0"
	w.api.put(podsKind, object{"metadata": object{"name": name, "namespace": namespace, "labels": template.Labels}, "spec": spec, "status": status})
	w.wait(second)
}

// layer creates a Recorder that records songs in layers, and runs its player.
func (w *world) layer(t *testing.T, changes ...func(*recording.Recorder)) {
	t.Helper()
	w.applyMuteAccess(t)
	w.addPhone()
	w.offerScreen(t, append([]func(*recording.Recorder){layering}, changes...)...)
	w.startPod(t, playerKey, playerContainer)
}

// allow sets the access mode of a volume claim.
func (w *world) allow(claim string, mode corev1.PersistentVolumeAccessMode) {
	w.api.put(volumesKind, object{"metadata": object{"name": claim, "namespace": namespace}, "spec": object{"accessModes": []any{string(mode)}}})
}

func (w *world) setRecorder(act func(spec object)) {
	w.api.edit(recordersKind, practiceKey, func(r object) { act(r["spec"].(object)) })
	w.wait(second)
}

func expectLayers(t *testing.T, r recording.Recorder, status conditions.Status, reason string, words ...string) {
	t.Helper()
	expect(t, recording.Recording{Status: recording.Status{Conditions: r.Status.Conditions}}, conditionLayersReady, status, reason, words...)
}

// created returns the objects that the operator created and didn't delete.
func (w *world) created() []string {
	w.api.mu.Lock()
	defer w.api.mu.Unlock()
	var left []string
	for _, request := range w.api.requests {
		verb, what, _ := strings.Cut(request, " ")
		switch verb {
		case "create":
			left = append(left, what)
		case "delete":
			left = slices.DeleteFunc(left, func(each string) bool { return each == what })
		}
	}
	slices.Sort(left)
	return left
}

func TestTheObjectsOfARecorder(t *testing.T) {
	t.Parallel()
	screen := []string{"deployments " + screenKey, "rolebindings " + screenKey, "serviceaccounts " + screenKey}
	splitter := []string{"deployments " + splitterKey, "rolebindings " + partsKey, "roles " + partsKey}
	finder := []string{"deployments " + chordsKeyInTest}
	tuner := []string{"deployments " + tunerKeyInTest}
	player := []string{"deployments " + playerKey, "rolebindings " + layersRoleKey}
	claim := []string{"resourceclaims " + namespace + "/" + newSinkClaim(new(practice()), sinkWish{studio.DefaultSinkClass, sinkSelector}).Name}
	conductor := []string{"deployments " + conductorKey, "rolebindings " + conductorKey, "roles " + conductorKey, "serviceaccounts " + conductorKey}
	keys := []string{"rolebindings " + namespace + "/" + recorderName + "-clock-keys", "roles " + namespace + "/" + recorderName + "-clock-keys"}
	clock := []string{"resourceclaims " + namespace + "/" + newClockClaim(new(practice()), clockName).Name}
	cases := []struct {
		name    string
		changes []func(*recording.Recorder)
		want    [][]string
	}{
		{"only a screen", nil, [][]string{screen}},
		{"a splitter", []func(*recording.Recorder){playingAlong}, [][]string{screen, splitter, claim}},
		{"a chord finder", []func(*recording.Recorder){findingChords("vocal")}, [][]string{screen, finder, claim}},
		{"a splitter and a chord finder", []func(*recording.Recorder){playingAlong, findingChords("phone")}, [][]string{screen, splitter, finder, claim}},
		{"a player", []func(*recording.Recorder){layering}, [][]string{screen, player, claim}},
		{"a tuner", []func(*recording.Recorder){tuning}, [][]string{screen, tuner, claim}},
		{"a tuner and a player, with one claim", []func(*recording.Recorder){tuning, layering}, [][]string{screen, tuner, player, claim}},
		{"both, with one claim", []func(*recording.Recorder){playingAlong, layering}, [][]string{screen, splitter, player, claim}},
		{"a conductor", []func(*recording.Recorder){clocking}, [][]string{screen, conductor, keys, claim, clock}},
		{"all three, with one claim for the Sink", []func(*recording.Recorder){playingAlong, layering, clocking}, [][]string{screen, splitter, player, conductor, keys, claim, clock}},
		{"a conductor without a screen", []func(*recording.Recorder){clocking, func(r *recording.Recorder) { r.Spec.Screen = nil }}, [][]string{conductor, claim, clock}},
		{"layers without a screen", []func(*recording.Recorder){layering, func(r *recording.Recorder) { r.Spec.Screen = nil }}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.applyMuteAccess(t)
				w.addPhone()
				w.api.put(midiClocksKind, midiClockNamed(clockName))
				w.offerScreen(t, c.changes...)
				w.wait(time.Hour)
				want := slices.Sorted(slices.Values(slices.Concat(c.want...)))
				if got := w.created(); !slices.Equal(got, want) {
					t.Errorf("the operator created\n%q, want\n%q", got, want)
				}
			})
		})
	}
}

func TestOneOfTheTwoGoesAndTheClaimStays(t *testing.T) {
	t.Parallel()
	cases := []struct{ field, gone, stays string }{
		{"playAlong", splitterKey, playerKey},
		{"layers", playerKey, splitterKey},
	}
	for _, c := range cases {
		t.Run(c.field, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.layer(t, playingAlong)
				before := w.claimsFor(t, componentSplitter)
				w.setRecorder(func(spec object) { delete(spec, c.field) })
				if w.api.exists(deploymentsKind, c.gone) || !w.api.exists(deploymentsKind, c.stays) {
					t.Errorf("want no Deployment %s, and still %s", c.gone, c.stays)
				}
				after := w.claimsFor(t, componentSplitter)
				if len(before) != 1 || len(after) != 1 || after[0].UID != before[0].UID {
					t.Errorf("the claims were %+v and are %+v, want the same one", before, after)
				}
				w.setRecorder(func(spec object) { delete(spec, "playAlong"); delete(spec, "layers") })
				if left := w.claimsFor(t, componentSplitter); len(left) != 0 {
					t.Errorf("the claims %+v are left, want none", left)
				}
			})
		})
	}
}

func TestThePlayerRunsFromTheRecordersImage(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.layer(t)
		pod := stored[deployment](t, w.api, deploymentsKind, playerKey).Spec.Template.Spec
		container := pod.Containers[0]
		want := strings.Fields("play --source-node " + backingNode + " --return 15,16 --outbox /outbox --archive /archive --port 8080")
		if container.Image != testImage || !slices.Equal(container.Args, want) {
			t.Errorf("the container runs %s %q, want %s %q", container.Image, container.Args, testImage, want)
		}
		if *pod.AutomountServiceAccountToken || *pod.SecurityContext.RunAsUser != recorderUser || pod.SecurityContext.FSGroup != nil ||
			!*container.SecurityContext.ReadOnlyRootFilesystem || *container.SecurityContext.AllowPrivilegeEscalation {
			t.Errorf("the pod is %+v, want one without a token or a privilege", pod)
		}
		if pod.PriorityClassName != playerPriority || container.Resources.Limits.Memory().IsZero() || container.Resources.Limits.Cpu().Sign() != 0 {
			t.Errorf("the pod has the class %q and the limits %v, want %s and only a memory limit", pod.PriorityClassName, container.Resources.Limits, playerPriority)
		}
		r := w.recorder(t)
		expectLayers(t, r, conditions.True, reasonLayersReady, "computer plays on the channels 15, 16")
		if want := addressOf(playerKey+"-0") + ":8080"; r.Status.PlayerAddress != want {
			t.Errorf("the address of the player is %q, want %q", r.Status.PlayerAddress, want)
		}
		expectNothingPruned(t, clone(r))
	})
}

func TestTheVolumesOfAPlayer(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, archive string
		volumes       []string
	}{
		{"two claims", archiveClaim, []string{outboxClaim, archiveClaim}},
		{"one claim for both", outboxClaim, []string{outboxClaim}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.layer(t, func(r *recording.Recorder) { r.Spec.Archive.ClaimName = c.archive })
				pod := stored[deployment](t, w.api, deploymentsKind, playerKey).Spec.Template.Spec
				if got := claimsMounted(pod); !slices.Equal(got, c.volumes) {
					t.Errorf("the pod has the claims %q, want %q", got, c.volumes)
				}
				for index, path := range []string{outboxPath, archivePath} {
					if held := pod.Containers[0].VolumeMounts[index]; held.MountPath != path || !held.ReadOnly {
						t.Errorf("the mount is %+v, want %s read-only", held, path)
					}
				}
			})
		})
	}
}

// secondMixer adds a Mixer to the Studio that the Recorder doesn't record from,
// and the computer plays on that one.
func secondMixer(s *studio.Studio) {
	s.Spec.Sources = append(s.Spec.Sources, studio.SourceEntry{Mixer: "booth", Channels: []studio.Channel{{Number: 1, Name: "talkback"}}})
	s.Status.Sources = append(s.Status.Sources, studio.SourceStatus{Name: "booth", SelectedSource: studio.SelectedSource{Source: "another", Node: "node-1"}})
	s.Spec.Playback[0].Mixer = "booth"
}

func TestWhatThePlayerMisses(t *testing.T) {
	t.Parallel()
	phone := func(changes ...func(*studio.Studio)) func(*world) {
		return func(w *world) { w.addPhone(changes...) }
	}
	alone := func(claim string) func(*world) {
		return func(w *world) { w.addPhone(); w.allow(claim, corev1.ReadWriteOncePod) }
	}
	without := func(claim string) func(*world) {
		return func(w *world) { w.addPhone(); w.api.remove(volumesKind, namespace+"/"+claim) }
	}
	cases := []struct {
		name   string
		before func(*world)
		reason string
		words  string
	}{
		{"no entry with that name", func(w *world) {
			w.api.put(studiosKind, practiceRoom(func(s *studio.Studio) { s.Spec.Playback, s.Status.Playback = nil, nil }))
		}, reasonPlaybackNotFound, "no playback named computer"},
		{"no Sink", phone(playsNothing("NoSink", "The Mixer has no Sink", noSink)), reasonPlaybackNotReady, "The Mixer has no Sink"},
		{"a playback on another Mixer", phone(secondMixer), reasonClocksDiffer, "has a clock of its own"},
		{"a Sink on another node", phone(func(s *studio.Studio) { s.Status.Playback[0].Node = "node-2" }), reasonClocksDiffer, "aren't one card"},
		{"no Studio", func(w *world) { w.api.remove(studiosKind, namespace+"/"+studioName) }, reasonStudioNotFound, studioName},
		{"a Source without a node", func(w *world) { w.addPhone(); w.api.put(sourcesKind, readySource()) }, reasonSourceNotReady, "PipeWire node"},
		{"an outbox for one pod", alone(outboxClaim), reasonOutboxNotShared, "ReadWriteOncePod"},
		{"an archive for one pod", alone(archiveClaim), reasonArchiveNotShared, "ReadWriteOncePod"},
		{"no outbox", without(outboxClaim), reasonOutboxMissing, outboxClaim},
		{"no archive", without(archiveClaim), reasonArchiveMissing, archiveClaim},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				c.before(w)
				w.offerScreen(t, layering)
				expectLayers(t, w.recorder(t), conditions.False, c.reason, c.words)
				if w.api.exists(deploymentsKind, playerKey) || len(w.claimsFor(t, componentSplitter)) != 0 {
					t.Error("there is a player, want none")
				}
				expectNothingPruned(t, clone(w.recorder(t)))
			})
		})
	}
}

func TestAPlayerStartsOnceItCanHaveItsOutbox(t *testing.T) {
	t.Parallel()
	for name, before := range map[string]func(*world){
		"no outbox":             func(w *world) { w.api.remove(volumesKind, outboxKey) },
		"an outbox for one pod": func(w *world) { w.allow(outboxClaim, corev1.ReadWriteOncePod) },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.addPhone()
				before(w)
				w.offerScreen(t, layering)
				w.allow(outboxClaim, corev1.ReadWriteOnce)
				w.wait(volumeRetry + second)
				if !w.api.exists(deploymentsKind, playerKey) {
					t.Errorf("there is no player: %+v", w.recorder(t).Status.Conditions)
				}
			})
		})
	}
}

// Somebody can move a Recorder that has a player to another outbox.
func TestAPlayerLeavesAnOutboxForOnePod(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.allow("fast-outbox", corev1.ReadWriteOncePod)
		w.layer(t)
		w.setRecorder(func(spec object) { spec["outbox"] = object{"claimName": "fast-outbox"} })
		expectLayers(t, w.recorder(t), conditions.False, reasonOutboxNotShared, "fast-outbox")
		if w.api.exists(deploymentsKind, playerKey) {
			t.Error("the player is still there")
		}
	})
}

func TestWhatThePlayersPodSays(t *testing.T) {
	t.Parallel()
	cases := []struct {
		state, reason string
		status        conditions.Status
		words         string
	}{
		{playerFailed, reasonPlayerFailed, conditions.False, "Check that the mixer is on"},
		{"taking", reasonLayersReady, conditions.True, ""},
	}
	for _, c := range cases {
		t.Run(c.state, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.layer(t)
				w.recorders.player.says(c.state)
				w.wait(second)
				expectLayers(t, w.recorder(t), c.status, c.reason, c.words)
			})
		})
	}
}

func TestAPlayerThatStopsAnsweringIsUnreachable(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.layer(t)
		w.recorders.player.change(func() { w.recorders.player.down = true })
		w.wait(unreachableAfter + 10*second)
		expectLayers(t, w.recorder(t), conditions.False, reasonPlayerUnreachable, "doesn't answer")
		w.recorders.player.change(func() { w.recorders.player.down = false })
		w.wait(maxReconnect + second)
		expectLayers(t, w.recorder(t), conditions.True, reasonLayersReady)
	})
}

func TestAPlayerThatStarts(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.applyMuteAccess(t)
		w.addPhone()
		w.offerScreen(t, layering)
		expectLayers(t, w.recorder(t), conditions.False, reasonPlayerStarting, "no pod yet")
	})
}

// A player sends twenty lines a second while a song plays.
func TestASongThatPlaysWritesNothing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.layer(t)
		before := w.api.count("")
		for _, state := range []string{"loading", "ready", "listening", "stopped", "countIn", "taking", "idle"} {
			w.recorders.player.says(state)
			w.wait(10 * second)
		}
		if got := w.api.count(""); got != before {
			t.Errorf("the operator wrote %d times, want never", got-before)
		}
	})
}

// studio-operator needs a moment after each edit of the Studio. A take must not
// end for that.
func TestThePlayerStaysWhileTheStudioIsRead(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.layer(t)
		w.api.edit(studiosKind, namespace+"/"+studioName, func(s object) {
			spec := s["spec"].(object)
			spec["groups"] = append(spec["groups"].([]any), object{"name": "voices", "members": []any{"vocal"}})
		})
		w.wait(second)
		if !w.api.exists(deploymentsKind, playerKey) || len(w.claimsFor(t, componentSplitter)) != 1 {
			t.Error("the player or its claim is gone, want both to stay")
		}
	})
}

func TestWithoutARoundTripTheConditionSaysSo(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.layer(t, func(r *recording.Recorder) { r.Spec.Layers.RoundTrip = "" })
		expectLayers(t, w.recorder(t), conditions.True, reasonLayersReady, "layers.roundTrip")
	})
}

func TestTheKeysCanMuteOnlyTheMixersOfTheirStudio(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.layer(t)
		screen := rbacv1.Subject{Kind: "ServiceAccount", Name: recorderName + "-screen", Namespace: namespace}
		rules := stored[clusterRole](t, w.api, clusterRolesKind, muteRole).Rules
		if want := muteRules([]string{"rack"}); len(rules) != 2 || !slices.Equal(rules[1].ResourceNames, want[1].ResourceNames) || !slices.Equal(rules[1].Verbs, []string{"get", "patch"}) || !slices.Equal(rules[0].Verbs, []string{"get", "list", "watch"}) {
			t.Errorf("the role has the rules %+v, want %+v", rules, want)
		}
		if got := stored[clusterRoleBinding](t, w.api, liveAccessKind, muteRole).Subjects; !slices.Equal(got, []rbacv1.Subject{screen}) {
			t.Errorf("the role is bound to %+v, want %+v", got, screen)
		}
		songs := stored[roleBinding](t, w.api, roleBindingsKind, layersRoleKey)
		if songs.RoleRef.Kind != "ClusterRole" || songs.RoleRef.Name != layersRole || !slices.Equal(songs.Subjects, []rbacv1.Subject{screen}) {
			t.Errorf("the access to the songs is %+v for %+v, want %s for %+v", songs.RoleRef, songs.Subjects, layersRole, screen)
		}

		w.setRecorder(func(spec object) { delete(spec, "layers") })
		left := stored[clusterRole](t, w.api, clusterRolesKind, muteRole).Rules
		if bound := stored[clusterRoleBinding](t, w.api, liveAccessKind, muteRole).Subjects; len(left) != 0 || len(bound) != 0 || w.api.exists(roleBindingsKind, layersRoleKey) {
			t.Errorf("the rules %+v and the subjects %+v are left, want none", left, bound)
		}
		r := w.recorder(t)
		if _, found := conditions.Find(r.Status.Conditions, conditionLayersReady); found || r.Status.PlayerAddress != "" {
			t.Errorf("the status is %+v, want nothing about layers", r.Status)
		}
	})
}

// A rule without a name would be about every Mixer.
func TestWithoutAMixerNobodyCanMute(t *testing.T) {
	t.Parallel()
	if rules := muteRules(nil); len(rules) != 0 {
		t.Errorf("the rules are %+v, want none", rules)
	}
}

// Somebody can update the operator without its CRDs or its other manifests.
func TestWithoutTheRestOfTheReleaseTheOperatorStillRecords(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		before func(*world)
		status conditions.Status
		reason string
		words  string
	}{
		{"no kind Song", func(w *world) { w.api.missing[songsKind] = true }, conditions.False, reasonSongKindMissing, "Apply the operator's manifests"},
		{"no access to Songs", func(w *world) { w.api.forbidden[songsKind] = true }, conditions.False, reasonAccessMissing, "may not read Songs"},
		{"no answer about Songs", func(w *world) { w.api.unanswered[songsKind] = true }, conditions.True, reasonLayersReady, ""},
		{"no role to mute", func(w *world) { w.api.remove(clusterRolesKind, muteRole) }, conditions.True, reasonLayersReady, "can't mute"},
		{"a role that can't change", func(w *world) { w.api.protected[clusterRolesKind] = true }, conditions.True, reasonLayersReady, "can't mute"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.applyMuteAccess(t)
				w.addPhone()
				c.before(w)
				w.offerScreen(t, layering)
				w.startPod(t, playerKey, playerContainer)
				expectLayers(t, w.recorder(t), c.status, c.reason, c.words)
				w.api.put(recordingsKind, tuesdayPractice())
				w.wait(second)
				w.say(lineCapturing)
				expect(t, w.recording(t), conditionCapturing, conditions.True, reasonSavingAudio)
				w.cluster.runs = []jobRun{archives(t)}
				w.disarm()
				w.expectSessionArchived(t)
			})
		})
	}
}

func TestARefusedPlayerIsReported(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.addPhone()
		w.api.overQuota[deploymentsKind] = true
		w.offerScreen(t, layering)
		w.wait(time.Minute)
		expectLayers(t, w.recorder(t), conditions.False, reasonCreateRefused, "exceeded quota")
		w.api.change(func(a *fakeAPI) { delete(a.overQuota, deploymentsKind) })
		w.wait(time.Hour)
		expectLayers(t, w.recorder(t), conditions.False, reasonPlayerStarting)
	})
}

// A volume that is on one node at a time stays on the player's node while the
// player runs. A Job elsewhere would wait for it.
func TestTheArchiveGoesToTheNodeOfThePlayer(t *testing.T) {
	t.Parallel()
	cases := []struct {
		mode corev1.PersistentVolumeAccessMode
		want bool
	}{{corev1.ReadWriteOnce, true}, {corev1.ReadWriteMany, false}}
	for _, c := range cases {
		t.Run(string(c.mode), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.allow(outboxClaim, c.mode)
				w.allow(archiveClaim, c.mode)
				w.layer(t)
				w.api.put(recordingsKind, tuesdayPractice())
				w.wait(second)
				w.say(lineCapturing)
				w.disarm()
				affinity := stored[job](t, w.api, jobsKind, archiveKey).Spec.Template.Spec.Affinity
				if (affinity != nil) != c.want {
					t.Fatalf("the Job has the affinity %+v, want one: %t", affinity, c.want)
				}
				if c.want && affinity.NodeAffinity.PreferredDuringSchedulingIgnoredDuringExecution[0].Preference.MatchFields[0].Values[0] != "node-1" {
					t.Errorf("the Job prefers %+v, want the player's node", affinity.NodeAffinity)
				}
				if affinity != nil && affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution != nil {
					t.Error("the archive waits for the player's node, want only a preference")
				}
			})
		})
	}
}

// Only a player that failed changes a condition.
func TestTheOperatorReadsEveryStateOfThePlayer(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for _, line := range linesOf(t, "play-state.jsonl") {
		state, err := readPlayerSaying([]byte(line))
		if err != nil || state.State == "" || state.works() == (state.State == playerFailed) || !state.works() && state.Message == "" {
			t.Errorf("the operator reads %+v and %v from %s", state, err, line)
		}
		seen[state.State] = true
	}
	if len(seen) != 9 {
		t.Errorf("the examples have the states %v, want all 9 of PLAYER.md", seen)
	}
}
