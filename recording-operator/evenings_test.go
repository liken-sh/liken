package main

// Control's part of an evening, for the operator. A file of testdata/evenings has
// what studio-control wrote while somebody pressed keys: one write in a line, and how
// long after the start of the evening it came. A test sends them to the API server at
// the same moments, and the test itself is the machines of the studio, as in every
// other test of the operator.
//
// A line has no value that another run makes anew. <uid of recordings/NAME> is the uid
// of that object, and <now> is the resourceVersion that the object has.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	apijson "k8s.io/apimachinery/pkg/util/json"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// eveningStart is when each of the files begins.
var eveningStart = time.Date(2026, 12, 22, 0, 15, 2, 0, time.UTC)

type controlWrite struct {
	After  string          `json:"after"`
	Method string          `json:"method"`
	To     string          `json:"to"`
	Body   json.RawMessage `json:"body"`
}

// evening is a world in which studio-control writes what a file says.
type evening struct {
	*world
	left []controlWrite
}

// startEvening runs the operator five seconds before the file begins.
func startEvening(t *testing.T, file string, changes ...func(*world)) *evening {
	t.Helper()
	raw, err := os.ReadFile("testdata/evenings/" + file + ".jsonl")
	if err != nil {
		t.Fatal(err)
	}
	e := &evening{world: newWorld(t)}
	for line := range strings.Lines(string(raw)) {
		var write controlWrite
		if err := json.Unmarshal([]byte(line), &write); err != nil {
			t.Fatalf("%s has the line %s: %v", file, line, err)
		}
		e.left = append(e.left, write)
	}
	time.Sleep(time.Until(eveningStart.Add(-5 * second)))
	e.api.put(recordersKind, practice())
	for _, change := range changes {
		change(e.world)
	}
	e.run(t)
	return e
}

// until sends every write up to the first one of what, such as "POST recordings",
// and lets the operator act on it.
func (e *evening) until(t *testing.T, what string) {
	t.Helper()
	at := slices.IndexFunc(e.left, func(w controlWrite) bool { return w.name() == what })
	if at < 0 {
		t.Fatalf("no write is left with %s", what)
	}
	for _, write := range e.left[:at+1] {
		e.send(t, write)
	}
	e.left = e.left[at+1:]
}

// rest sends all the others.
func (e *evening) rest(t *testing.T) {
	t.Helper()
	for _, write := range e.left {
		e.send(t, write)
	}
	e.left = nil
}

func (w controlWrite) name() string {
	resource, _, _, _ := w.target()
	return w.Method + " " + resource
}

func (w controlWrite) target() (resource, namespace, name string, status bool) {
	to, _ := url.Parse(w.To)
	return splitPath(to.Path)
}

var placeholder = regexp.MustCompile(`<uid of [^>]+>|<now>`)

func (e *evening) send(t *testing.T, write controlWrite) {
	t.Helper()
	after, err := time.ParseDuration(write.After)
	if err != nil {
		t.Fatal(err)
	}
	e.wait(time.Until(eveningStart.Add(after)))
	e.expectAllowed(t, write)

	resource, namespace, name, _ := write.target()
	key := strings.TrimPrefix(namespace+"/"+name, "/")
	body := placeholder.ReplaceAllStringFunc(string(write.Body), func(found string) string {
		if found == "<now>" {
			return stored[metav1.PartialObjectMetadata](t, e.api, resource, key).ResourceVersion
		}
		kind, name, _ := strings.Cut(strings.TrimSuffix(strings.TrimPrefix(found, "<uid of "), ">"), "/")
		return string(stored[metav1.PartialObjectMetadata](t, e.api, kind, namespace+"/"+name).UID)
	})
	request, err := http.NewRequestWithContext(t.Context(), write.Method, apiservertest.Host+write.To, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", map[string]string{http.MethodPost: "application/json", http.MethodPatch: "application/merge-patch+json"}[write.Method])
	response, err := e.api.server.Client().Do(request)
	if err != nil {
		t.Fatalf("%s %s: %v", write.Method, write.To, err)
	}
	answer, _ := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if response.StatusCode >= http.StatusMultipleChoices {
		t.Fatalf("%s %s: %s: %s", write.Method, write.To, response.Status, answer)
	}
	// This one keeps whole numbers whole, as the API server does.
	var written object
	if err := apijson.Unmarshal(answer, &written); err != nil {
		t.Fatalf("decoding %s: %v", answer, err)
	}
	if crdOf[written["kind"].(string)] != "" {
		expectNothingPruned(t, written)
	}
	synctest.Wait()
}

// expectAllowed checks that the account of the screen's pod has the right to a write.
// Its rights are the bindings that the operator wrote, with the ClusterRoles of
// deploy/rbac.yaml.
func (e *evening) expectAllowed(t *testing.T, write controlWrite) {
	t.Helper()
	resource, namespace, name, status := write.target()
	verb := map[string]string{http.MethodPost: "create", http.MethodPatch: "patch"}[write.Method]
	if status {
		resource += "/status"
	}
	group := strings.Split(write.To, "/")[2]
	if !slices.ContainsFunc(e.rulesOfTheScreen(t, namespace), func(rule rbacv1.PolicyRule) bool {
		return slices.Contains(rule.APIGroups, group) && slices.Contains(rule.Resources, resource) && slices.Contains(rule.Verbs, verb) &&
			(len(rule.ResourceNames) == 0 || slices.Contains(rule.ResourceNames, name))
	}) {
		t.Errorf("the screen's pod may not %s %s %s, which control sends", verb, resource, name)
	}
}

func (e *evening) rulesOfTheScreen(t *testing.T, namespace string) []rbacv1.PolicyRule {
	t.Helper()
	isScreen := func(subjects []rbacv1.Subject) bool {
		return slices.ContainsFunc(subjects, func(s rbacv1.Subject) bool { return s.Name == recorderName+"-screen" })
	}
	var refs []rbacv1.RoleRef
	e.api.change(func(a *fakeAPI) {
		for key, each := range a.objects[roleBindingsKind] {
			if binding := convert[rbacv1.RoleBinding](t, each); strings.HasPrefix(key, namespace+"/") && isScreen(binding.Subjects) {
				refs = append(refs, binding.RoleRef)
			}
		}
		for _, each := range a.objects[liveAccessKind] {
			if binding := convert[rbacv1.ClusterRoleBinding](t, each); isScreen(binding.Subjects) {
				refs = append(refs, binding.RoleRef)
			}
		}
	})
	var rules []rbacv1.PolicyRule
	for _, ref := range refs {
		switch {
		case ref.Kind == "Role":
			rules = append(rules, stored[rbacv1.Role](t, e.api, rolesKind, namespace+"/"+ref.Name).Rules...)
		case e.api.exists(clusterRolesKind, ref.Name):
			// The operator writes the rules of this one.
			rules = append(rules, stored[rbacv1.ClusterRole](t, e.api, clusterRolesKind, ref.Name).Rules...)
		default:
			rules = append(rules, readManifest[rbacv1.ClusterRole](t, "deploy/rbac.yaml", "kind: ClusterRole\nmetadata:\n  name: "+ref.Name+"\n").Rules...)
		}
	}
	return rules
}

// onlySession returns the Recording of the evening.
func (e *evening) onlySession(t *testing.T) recording.Recording {
	t.Helper()
	var sessions []recording.Recording
	e.api.change(func(a *fakeAPI) {
		for _, each := range a.objects[recordingsKind] {
			sessions = append(sessions, convert[recording.Recording](t, each))
		}
	})
	if len(sessions) != 1 {
		t.Fatalf("there are %d Recordings, want one", len(sessions))
	}
	return sessions[0]
}

func TestASessionOfTheSpaceBar(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e := startEvening(t, "a-session-of-the-space-bar")
		e.until(t, "POST recordings")
		e.say(lineCapturing)
		expect(t, e.onlySession(t), conditionCapturing, conditions.True, reasonSavingAudio)

		e.cluster.runs = []jobRun{{message: readTestdata(t, "report.json")}}
		e.until(t, "PATCH recordings")
		e.wait(time.Minute)
		if got := e.commands(); got != "archive" {
			t.Errorf("the Jobs were %q, want one that archives the session", got)
		}
		expect(t, e.onlySession(t), conditionArchived, conditions.True, reasonFilesVerified)
	})
}

// The song says after the evening where its takes are, and the session file says
// which song the takes belong to.
func TestASongInLayers(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e := startEvening(t, "a-song-in-layers", func(w *world) {
			w.applyMuteAccess(t)
			w.addPhone()
			w.api.put(recordersKind, practice(layering))
		})
		e.startPod(t, playerKey, playerContainer)
		e.until(t, "POST recordings")
		e.say(lineCapturing)
		e.cluster.runs = []jobRun{{message: readTestdata(t, "report.json")}}
		e.rest(t)
		e.wait(time.Minute)

		session := e.onlySession(t)
		expect(t, session, conditionArchived, conditions.True, reasonFilesVerified)
		song := stored[recording.Song](t, e.api, songsKind, namespace+"/"+session.Spec.Song)
		if len(song.Spec.Layers) != 2 || len(song.Spec.Takes) != 4 || len(song.Spec.Sections) != 1 {
			t.Errorf("the song is %+v, want 2 layers, 4 takes and a section", song.Spec)
		}
		if held := song.Status.Recordings; len(held) != 1 || held[0].Name != session.Metadata.Name || held[0].Archive == nil || held[0].Archive.Directory != session.Status.Archive.Directory {
			t.Errorf("the status of the song has the recordings %s, want the directory of the session", marshaled(t, held))
		}
		if file := e.session(t); file.Song == nil || len(file.Song.Takes) != 4 || len(file.Song.Sections) != 1 {
			t.Errorf("the session file has the song %+v, want it with its takes and its section", file.Song)
		}
	})
}

// The session saves the song of the phone beside the instruments, and which of its
// parts were out.
func TestASessionWithABackingTrack(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e := startEvening(t, "a-backing-track", func(w *world) {
			w.applyMuteAccess(t)
			w.addPhone()
			w.api.put(mixersKind, object{"metadata": object{"name": "rack"}, "spec": object{}, "status": object{}})
			w.api.put(recordersKind, practice(playingAlong))
		})
		e.startSplitterPod(t, splitterRuns())
		e.until(t, "POST recordings")
		e.recorders.change(func() { e.recorders.backing = e.recorders.lines[lineCapturing] })
		e.say(lineCapturing)
		expect(t, e.onlySession(t), conditionCapturing, conditions.True, reasonSavingAudio)
		e.rest(t)
		e.wait(10 * second)

		var choices []string
		for _, each := range e.onlySession(t).Status.PlayAlong.Without {
			choices = append(choices, strings.Join(each.Parts, "+"))
		}
		if got := strings.Join(choices, " "); got != "vocals  bass" {
			t.Errorf("the status has the parts %q, want the vocals, none, and the bass", got)
		}
		if e.commands() == "" {
			t.Error("no Job archives the session")
		}
	})
}

// jamming has a clock and a drummer that follows it.
func (w *world) jamming(t *testing.T, changes ...func(*recording.Recorder)) {
	t.Helper()
	w.addPhone()
	w.api.change(func(*fakeAPI) { w.cluster.ports[clockSelector(t)] = true })
	w.api.put(midiClocksKind, midiClockNamed(clockName))
	w.api.put(recordersKind, practice(append([]func(*recording.Recorder){clocking}, changes...)...))
	w.api.put(sequencersKind, drumsObject(clockName))
}

func TestAJamWithTheClock(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e := startEvening(t, "a-jam-with-the-clock", func(w *world) { w.jamming(t) })
		e.startConductor(t)
		e.followClock(t)
		clock := func() recording.ClockStatus { return *e.recorder(t).Status.Clock }

		e.until(t, "PATCH recorders")
		e.wait(second)
		if got := clock(); !got.Running || got.StartAt != "2026-12-22T00:15:10.000Z" || got.BeatsPerMinute != 100 {
			t.Errorf("after J, status.clock is %+v, want that it runs at 100", got)
		}
		e.until(t, "POST recordings")
		e.say(lineCapturing)
		e.until(t, "PATCH recorders")
		e.wait(second)
		if got := clock(); !got.Running || got.BeatsPerMinute != 102 {
			t.Errorf("after the tempo, status.clock is %+v, want that it runs at 102", got)
		}
		e.until(t, "PATCH recorders")
		e.recorders.conductor.ends()
		e.wait(second)
		if got := clock(); got.Running || got.Reason != "" {
			t.Errorf("after J, status.clock is %+v, want a clock that somebody stopped", got)
		}
		e.rest(t)
		session := e.onlySession(t)
		if held := session.Spec.Clock; held == nil || held.Recorder != recorderName || *session.Spec.Armed {
			t.Errorf("the session is %+v, want one that ended, with the clock of its Recorder", session.Spec)
		}
	})
}

// A loop changes only what follow-clock and the Sequencers read, so the operator has
// no write of its own for it.
func TestALoopIsNoReasonToWrite(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		e := startEvening(t, "a-loop", func(w *world) { w.jamming(t) })
		e.startConductor(t)
		e.followClock(t)
		e.wait(second)
		before := e.recorder(t).Status
		for range 3 {
			e.until(t, "PATCH recorders")
		}
		e.wait(100 * time.Millisecond)
		after := e.recorder(t)
		if got := after.Spec.Clock.Loop.Bars; !slices.Equal(got, []string{"Am", "F", "C G"}) {
			t.Errorf("the loop is %q, want the bars that somebody typed", got)
		}
		if len(after.Status.Conditions) != len(before.Conditions) || after.Status.Clock.StartAt != before.Clock.StartAt {
			t.Errorf("the status went from %+v to %+v, want no change", before, after.Status)
		}
		e.rest(t)
		e.wait(second)
		if got := e.recorder(t).Status.Clock; !got.Running {
			t.Errorf("status.clock is %+v, want that the clock runs", got)
		}
	})
}
