package main

// Requests from the operator to its solver and outbox pods. Both serve
// JSON over plain HTTP inside the cluster, and report a failure as a
// non-2xx status with a line of text, which peer returns in its error.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// statusError is the error of a request that got a status other than 2xx.
type statusError struct {
	request string
	status  string
	code    int
	// reason is the line of text in the response.
	reason string
}

func (e *statusError) Error() string {
	return fmt.Sprintf("%s returned %s: %s", e.request, e.status, e.reason)
}

// peer sends one request to a pod, with body as JSON, and decodes the JSON
// response into out. Pass a nil body for a request that has none, and a nil
// out for a request whose response has none, such as the delete of a
// centering frame.
func (o *operator) peer(ctx context.Context, method, url string, body, out any) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	request, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return err
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := o.peerClient.Do(request)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode/100 != 2 {
		text, _ := io.ReadAll(io.LimitReader(response.Body, 1024))
		return &statusError{request: method + " " + url, status: response.Status, code: response.StatusCode, reason: strings.TrimSpace(string(text))}
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(response.Body).Decode(out)
}

// plate-solver can be away for some seconds, when the kubelet restarts it
// or its pod. No event says when it answers again, so patientPeer sends the
// request again after peerWait. It gives up when a try fails more than
// peerPatience after the first one began.
const (
	peerWait     = 5 * time.Second
	peerPatience = time.Minute
)

// patientPeer posts one request to an outbox pod or a solver, and tries again
// while the pod can't be reached or has no answer of plate-solver. Any
// other status is the pod's final word. Each try has the given timeout.
func (o *operator) patientPeer(ctx context.Context, timeout time.Duration, url string, body, out any) error {
	started := time.Now()
	for {
		try, cancel := context.WithTimeout(ctx, timeout)
		err := o.peer(try, http.MethodPost, url, body, out)
		cancel()
		var refused *statusError
		if err == nil || time.Since(started) >= peerPatience ||
			errors.As(err, &refused) && refused.code != http.StatusServiceUnavailable {
			return err
		}
		fmt.Fprintf(o.logs, "%s: trying again in %s: %v\n", managedBy, peerWait, err)
		select {
		case <-time.After(peerWait):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
