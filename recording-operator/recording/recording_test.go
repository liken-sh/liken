package recording

import (
	"encoding/json"
	"testing"
	"time"
)

func TestActive(t *testing.T) {
	yes, no, now := true, false, time.Now()
	cases := []struct {
		name    string
		armed   *bool
		deleted *time.Time
		want    bool
	}{
		{"armed by default", nil, nil, true},
		{"armed", &yes, nil, true},
		{"disarmed", &no, nil, false},
		{"armed and deleted", &yes, &now, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := Recording{Metadata: Metadata{DeletionTimestamp: c.deleted}, Spec: Spec{Armed: c.armed}}
			if got := r.Active(); got != c.want {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

// The operator's status write sends the whole object, and an empty
// `channels` or `status` would be a change that nobody made.
func TestAnUnsetFieldIsLeftOut(t *testing.T) {
	body, err := json.Marshal(Recording{Metadata: Metadata{Name: "tuesday-practice"}, Spec: Spec{Studio: "practice-room"}})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"metadata":{"name":"tuesday-practice"},"spec":{"studio":"practice-room","outbox":{"claimName":""},"archive":{"claimName":""}}}`
	if string(body) != want {
		t.Errorf("got %s, want %s", body, want)
	}
}

func TestPath(t *testing.T) {
	if got, want := Path("music", "tuesday-practice"), "/apis/recording.liken.sh/v1alpha1/namespaces/music/recordings/tuesday-practice"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
