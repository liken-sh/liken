package solver

// The program that serves this API is in frames/, and is written in Rust. Its
// tests give each request of testdata/answers.json and check the answer. These
// tests read the same file with the types of the operator.

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

type recorded struct {
	Name    string `json:"name"`
	Request struct {
		Path string          `json:"path"`
		JSON json.RawMessage `json:"json"`
	} `json:"request"`
	Answer struct {
		Status int             `json:"status"`
		JSON   json.RawMessage `json:"json"`
	} `json:"answer"`
}

// sameFields reads JSON into message, writes the message again, and fails when
// a field is lost or added.
func sameFields(t *testing.T, raw json.RawMessage, message any) {
	t.Helper()
	if err := json.Unmarshal(raw, message); err != nil {
		t.Fatal(err)
	}
	again, err := json.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	var got, want any
	if err := json.Unmarshal(again, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the message is written as\n%s\nwant\n%s", again, raw)
	}
}

func TestTheOperatorReadsAndWritesTheMessagesOfTheSolverPod(t *testing.T) {
	raw, err := os.ReadFile("testdata/answers.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []recorded
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	messages := map[string]func() any{
		PathSolve:   func() any { return &SolveResponse{} },
		PathCatalog: func() any { return &Catalog{} },
	}
	solved := 0
	for _, c := range cases {
		message, known := messages[c.Request.Path]
		if c.Answer.Status != 200 || !known {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			sameFields(t, c.Answer.JSON, message())
		})
		solved++
	}
	if solved < 6 {
		t.Errorf("%d answers with a message, want 6 or more", solved)
	}
	// The first case has every field of a request.
	t.Run("a request", func(t *testing.T) {
		sameFields(t, cases[0].Request.JSON, &SolveRequest{})
	})
}
