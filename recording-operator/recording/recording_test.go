package recording

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestActive(t *testing.T) {
	t.Parallel()
	yes, no, now := true, false, time.Now()
	cases := []struct {
		name    string
		armed   *bool
		deleted *time.Time
		ended   *time.Time
		want    bool
	}{
		{"armed by default", nil, nil, nil, true},
		{"armed", &yes, nil, nil, true},
		{"disarmed", &no, nil, nil, false},
		{"armed and deleted", &yes, &now, nil, false},
		{"armed and ended by its limit", &yes, nil, &now, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := Recording{Metadata: Metadata{DeletionTimestamp: c.deleted}, Spec: Spec{Armed: c.armed}, Status: Status{EndedAt: c.ended}}
			if got := r.Active(); got != c.want {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

// The operator's status write sends the whole object, and an empty
// `channels` or `status` would be a change that nobody made.
func TestAnUnsetFieldIsLeftOut(t *testing.T) {
	t.Parallel()
	body, err := json.Marshal(Recording{Metadata: Metadata{Name: "tuesday-practice"}, Spec: Spec{Studio: "practice-room"}})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"metadata":{"name":"tuesday-practice"},"spec":{"studio":"practice-room","outbox":{"claimName":""},"archive":{"claimName":""}}}`
	if string(body) != want {
		t.Errorf("got %s, want %s", body, want)
	}
}

func TestPaths(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, got, want string }{
		{"a Recording", Path("music", "tuesday-practice"), "/apis/recording.liken.sh/v1alpha1/namespaces/music/recordings/tuesday-practice"},
		{"the Recordings of a namespace", RecordingsIn("music"), "/apis/recording.liken.sh/v1alpha1/namespaces/music/recordings"},
		{"a Recorder", RecorderPath("music", "practice"), "/apis/recording.liken.sh/v1alpha1/namespaces/music/recorders/practice"},
		{"the Recorders of a namespace", RecordersIn("music"), "/apis/recording.liken.sh/v1alpha1/namespaces/music/recorders"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.got != c.want {
				t.Errorf("got %s, want %s", c.got, c.want)
			}
		})
	}
}

// A value that nobody can read sets no limit, because a limit that is
// wrong would end a session that can't be repeated.
func TestTimeLimit(t *testing.T) {
	t.Parallel()
	cases := []struct {
		value string
		want  time.Duration
		set   bool
	}{
		{"12h", 12 * time.Hour, true},
		{"1h30m", 90 * time.Minute, true},
		{"", 0, false},
		{"0s", 0, false},
		{"-1h", 0, false},
		{"twelve hours", 0, false},
	}
	for _, c := range cases {
		t.Run(c.value, func(t *testing.T) {
			got, set := Spec{MaxDuration: c.value}.TimeLimit()
			if set != c.set || set && got != c.want {
				t.Errorf("got %v, %v, want %v, %v", got, set, c.want, c.set)
			}
		})
	}
}

// A new Recording repeats every setting of the Recorder, so that a press
// records what the Recorder says.
func TestANewRecordingHasTheSettingsOfTheRecorder(t *testing.T) {
	t.Parallel()
	recorder := Recorder{Metadata: Metadata{Name: "practice", Namespace: "music"}, Spec: RecorderSpec{
		Studio: "practice-room", Channels: Channels{Include: []string{"drums"}}, Outbox: Volume{ClaimName: "recording-outbox"},
		Archive: Volume{ClaimName: "recordings"}, TimeZone: "Europe/Paris", MaxDuration: "4h", Screen: &Screen{ResourceClaimTemplateName: "practice-screen"},
	}}
	got := recorder.NewRecording("practice-now")
	armed := true
	want := Spec{Armed: &armed, Studio: "practice-room", Channels: Channels{Include: []string{"drums"}}, Outbox: Volume{ClaimName: "recording-outbox"},
		Archive: Volume{ClaimName: "recordings"}, TimeZone: "Europe/Paris", MaxDuration: "4h"}
	if got.Metadata.Name != "practice-now" || got.Metadata.Namespace != "music" || !reflect.DeepEqual(got.Spec, want) {
		t.Errorf("got %+v, want the spec %+v", got, want)
	}
}

// A black screen says nothing, so a value that nobody can read keeps it lit.
func TestDarkTime(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		screen *Screen
		want   time.Duration
		dark   bool
	}{
		{"ten minutes", &Screen{DarkAfter: "10m"}, 10 * time.Minute, true},
		{"never", &Screen{DarkAfter: "0s"}, 0, false},
		{"no value, as from an older CRD", &Screen{}, 0, false},
		{"not a duration", &Screen{DarkAfter: "soon"}, 0, false},
		{"no screen", nil, 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, dark := RecorderSpec{Screen: c.screen}.DarkTime()
			if got != c.want || dark != c.dark {
				t.Errorf("got %v, %v, want %v, %v", got, dark, c.want, c.dark)
			}
		})
	}
}
