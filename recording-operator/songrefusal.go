package main

import (
	"fmt"
	"net/http"
)

// refusedSong is an answer to a request for a Song. Its text has only the status,
// because the API server quotes the value that it refuses. That can be a name, and
// somebody can type a password by mistake.
type refusedSong struct {
	status int
	err    error
}

func (e *refusedSong) Error() string {
	return fmt.Sprintf("the API server answered %d %s", e.status, http.StatusText(e.status))
}

func (e *refusedSong) Unwrap() error { return e.err }

// withoutNames hides the text of an answer. status is 0 when none came, and the
// error then has nothing from the API server.
func withoutNames(status int, err error) error {
	if err == nil || status < http.StatusBadRequest {
		return err
	}
	return &refusedSong{status, err}
}
