package main

import (
	"fmt"
	"net/http"
)

// withoutNames hides the text of an answer to a request for a Song, and leaves its status. The API
// server quotes the value that it refuses. That can be a name, and somebody can type a password by
// mistake. status is 0 when no answer came, and the error then has nothing from the API server.
func withoutNames(status int, err error) error {
	if err == nil || status < http.StatusBadRequest {
		return err
	}
	return fmt.Errorf("the API server answered %d %s", status, http.StatusText(status))
}
