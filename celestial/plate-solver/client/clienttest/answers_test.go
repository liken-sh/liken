package clienttest_test

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/liken-sh/liken/celestial/plate-solver/client"
)

// file is one file of answers/, with the types of the client.
type file[Question, Answer any] struct {
	Question Question `json:"question"`
	Answer   Answer   `json:"answer"`
}

// The Rust tests check that the server gives these answers to these
// questions. So when the client's types have every field of a file, and no
// other field, the client and the server agree on the names.
func TestTheClientHasEveryFieldOfTheServer(t *testing.T) {
	cases := []struct {
		name string
		into any
	}{
		{"ready", &file[any, client.ReadyAnswer]{}},
		{"stars", &file[client.StarsQuestion, client.StarsAnswer]{}},
		{"solve", &file[client.SolveQuestion, client.SolveAnswer]{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			text, err := os.ReadFile("answers/" + c.name + ".json")
			if err != nil {
				t.Fatal(err)
			}
			decoder := json.NewDecoder(bytes.NewReader(text))
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(c.into); err != nil {
				t.Fatalf("a field of the server is not in the client: %v", err)
			}
			again, err := json.Marshal(c.into)
			if err != nil {
				t.Fatal(err)
			}
			if got, want := decoded(t, again), decoded(t, text); !reflect.DeepEqual(got, want) {
				t.Errorf("the client writes %v, want %v", got, want)
			}
		})
	}
}

func decoded(t *testing.T, text []byte) any {
	t.Helper()
	var value any
	if err := json.Unmarshal(text, &value); err != nil {
		t.Fatal(err)
	}
	return value
}
