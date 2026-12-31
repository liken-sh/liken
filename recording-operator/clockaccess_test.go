package main

import (
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

const drumsKey = namespace + "/drums"

func clockKeysKey() string { return namespace + "/" + clockAccessName(new(practice())) }

func withRoomClock(r *recording.Recorder) {
	r.Spec.Clock = &recording.Clock{Name: "desk", Playback: "computer"}
}

func drumsObject(clock string) object {
	return object{
		"metadata": object{"name": "drums", "namespace": namespace},
		"spec":     object{"clock": clock, "plays": object{"synthesizer": "sound-module", "channel": 10}, "pattern": "straight-eighths"},
		"status": object{
			"patterns": []any{
				object{"name": "straight-eighths", "style": "rock", "beats": 4, "unit": 4},
				object{"name": "medium-swing", "style": "jazz", "beats": 4, "unit": 4},
			},
			"conditions": []any{object{"type": "Ready", "status": "True", "reason": "CablesConnected"}},
		},
	}
}

func TestTheKeysCanChangeOnlyWhatFollowsTheClock(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		other := drumsObject("another")
		meta(other)["name"] = "elsewhere"
		w.api.put(sequencersKind, drumsObject("desk"))
		w.api.put(sequencersKind, other)
		w.offerScreen(t, withRoomClock)
		names := func() string {
			held := stored[role](t, w.api, rolesKind, clockKeysKey())
			body, _ := json.Marshal(held.Rules)
			return string(body)
		}
		rules := func(patched string) string {
			return `[{"verbs":["patch"],"apiGroups":["recording.liken.sh"],"resources":["recorders"],"resourceNames":["` + recorderName + `"]},` +
				`{"verbs":["list","watch"],"apiGroups":["midi.liken.sh"],"resources":["sequencers"]}` + patched + `]`
		}
		of := func(list string) string {
			return `,{"verbs":["patch"],"apiGroups":["midi.liken.sh"],"resources":["sequencers"],"resourceNames":[` + list + `]}`
		}
		if got, want := names(), rules(of(`"drums"`)); got != want {
			t.Errorf("the Role has\n%s\nand not\n%s", got, want)
		}
		w.api.edit(sequencersKind, namespace+"/elsewhere", func(o object) { o["spec"].(object)["clock"] = "desk" })
		wait(second)
		if got, want := names(), rules(of(`"drums","elsewhere"`)); got != want {
			t.Errorf("with a second one the Role has\n%s\nand not\n%s", got, want)
		}
		w.api.remove(sequencersKind, namespace+"/elsewhere")
		w.api.remove(sequencersKind, drumsKey)
		wait(second)
		if got, want := names(), rules(""); got != want {
			t.Errorf("without any the Role has\n%s\nand not\n%s", got, want)
		}
		binding := stored[roleBinding](t, w.api, roleBindingsKind, clockKeysKey())
		if binding.RoleRef.Name != clockAccessName(new(practice())) || len(binding.Subjects) != 1 || binding.Subjects[0].Name != screenName(new(practice())) {
			t.Errorf("the RoleBinding is %+v", binding)
		}
		w.api.edit(recordersKind, practiceKey, func(o object) { delete(o["spec"].(object), "clock") })
		wait(second)
		if w.api.exists(rolesKind, clockKeysKey()) || w.api.exists(roleBindingsKind, clockKeysKey()) {
			t.Error("the access is still there without a clock")
		}
	})
}

// An update of the operator without its other manifests changes nothing about a
// session.
func TestARefusedAccessToTheClockIsNoLoop(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.api.protected[rolesKind] = true
		w.api.put(sequencersKind, drumsObject("another"))
		w.offerScreen(t, withRoomClock)
		w.api.edit(sequencersKind, drumsKey, func(o object) { o["spec"].(object)["clock"] = "desk" })
		wait(time.Hour)
		if tries := w.api.refused; tries < 2 || tries > 20 {
			t.Errorf("the operator tried %d times in an hour", tries)
		}
		expectScreen(t, w.recorder(t), conditions.False, reasonScreenStarting)
	})
}
