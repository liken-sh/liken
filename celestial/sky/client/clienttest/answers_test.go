package clienttest_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"reflect"
	"testing"

	"github.com/liken-sh/liken/celestial/sky/client"
	"github.com/liken-sh/liken/celestial/sky/client/clienttest"
)

// The Rust tests check that the server gives these answers to these
// questions. So when the client's type can write a question again, and the
// fake sends the answer that is in the file, the client and the server agree
// on every field and on every null.
func TestTheClientHasEveryFieldOfTheServer(t *testing.T) {
	cases := []struct {
		name     string
		question any
	}{
		{"position", &client.PositionQuestion{}},
		{"body", &client.BodyQuestion{}},
		{"rise", &client.RiseQuestion{}},
		{"night", &client.NightQuestion{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			text, err := os.ReadFile("answers/" + c.name + ".json")
			if err != nil {
				t.Fatal(err)
			}
			var file struct{ Question, Answer json.RawMessage }
			if err := json.Unmarshal(text, &file); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(file.Question, c.question); err != nil {
				t.Fatal(err)
			}
			question, err := json.Marshal(c.question)
			if err != nil {
				t.Fatal(err)
			}
			same(t, "the question", question, file.Question)
			same(t, "the answer", ask(t, clienttest.Start(t), c.name, question), file.Answer)
		})
	}
}

// ask sends JSON to a fake with no client, and returns the JSON it answers.
func ask(t *testing.T, server *clienttest.Server, name string, question []byte) []byte {
	t.Helper()
	response, err := transport(server).Post("http://sky/"+name, "application/json", bytes.NewReader(question))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return answer
}

func transport(server *clienttest.Server) *http.Client {
	return &http.Client{Transport: &http.Transport{
		DisableKeepAlives: true,
		DialContext:       func(ctx context.Context, _, _ string) (net.Conn, error) { return server.Dial(ctx) },
	}}
}

func same(t *testing.T, what string, got, want []byte) {
	t.Helper()
	var gotten, wanted any
	if err := json.Unmarshal(got, &gotten); err != nil {
		t.Fatalf("%s is %s: %v", what, got, err)
	}
	if err := json.Unmarshal(want, &wanted); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotten, wanted) {
		t.Errorf("%s is %s, want %s", what, got, want)
	}
}
