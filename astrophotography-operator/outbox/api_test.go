package outbox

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

func fromFile[T any](t *testing.T, name string) T {
	t.Helper()
	raw, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	var value T
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatal(err)
	}
	return value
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

func TestTheOperatorReadsAndWritesTheMessagesOfTheOutboxPod(t *testing.T) {
	messages := map[string]func() any{
		PathExtract: func() any { return &ExtractResponse{} },
		PathOutbox:  func() any { return &ContentsResponse{} },
	}
	read := 0
	for _, c := range fromFile[[]recorded](t, "testdata/answers.json") {
		message, known := messages[c.Request.Path]
		if c.Answer.Status != 200 || !known {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			sameFields(t, c.Answer.JSON, message())
			if c.Request.JSON != nil {
				sameFields(t, c.Request.JSON, &ExtractRequest{})
			}
		})
		read++
	}
	if read < 6 {
		t.Errorf("%d answers with a message, want 6 or more", read)
	}
}
