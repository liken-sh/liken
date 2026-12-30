package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// The API server quotes the value that it refuses, and each edit sends every
// layer. Somebody can have typed a password by mistake.
func TestNoRefusalOfASongHasAName(t *testing.T) {
	t.Parallel()
	const secret = "hunter2"
	refuse := func(status int) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = fmt.Fprintf(w, `{"kind":"Status","message":"Song x is invalid: spec.layers[0].name: Invalid value: %q"}`, secret)
		})
	}
	writes := map[string]func(d *songDesk){
		"a name": func(d *songDesk) { d.edit(nameLayer("l1", secret)) },
		"a take": func(d *songDesk) { d.editTake(change([]songEdit{nameLayer("l1", secret), takes("t1")})) },
		"a new Song": func(d *songDesk) {
			song := aNewSong()
			song.Metadata.Name, song.Spec.Title = "another", secret
			d.writer.create(4, song, time.Now().Add(editLimit))
		},
	}
	for name, write := range writes {
		for _, status := range []int{403, 422, 429, 500} {
			t.Run(fmt.Sprintf("%s and %d", name, status), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					d := withSong(t)
					d.network.reach(apiservertest.Start(t, refuse(status)))
					write(d)
					wait(2 * editLimit)
					d.mu.Lock()
					said := append([]string{d.writer.trouble(writtenName)}, d.logs...)
					d.mu.Unlock()
					for _, result := range d.writer.take() {
						said = append(said, result.complaint)
					}
					text := strings.Join(said, "\n")
					if strings.Contains(text, secret) || strings.TrimSpace(text) == "" {
						t.Errorf("the log and the page say\n%s\nwant something without the name", text)
					}
				})
			})
		}
	}
}

func TestARefusedStatusOfASongHasNoNameInTheLog(t *testing.T) {
	t.Parallel()
	err := withoutNames(422, fmt.Errorf("PUT /songs/x/status: 422: hunter2"))
	if got, want := err.Error(), "the API server answered 422 Unprocessable Entity"; got != want {
		t.Errorf("the error is %q, want %q", got, want)
	}
	if err := withoutNames(200, nil); err != nil {
		t.Errorf("the error is %v, want none", err)
	}
}
