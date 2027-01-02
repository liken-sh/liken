package main

// A reservation's outbox pod is the pod that mounts the outbox claim on the
// camera's node. The runner reads the outbox from it: the free space
// before each exposure, and whether a frame is in the outbox when the
// driver did not report saving it or when the runner resumes after a
// restart.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/liken-sh/liken/astrophotography-operator/outbox"
)

// outboxTimeout limits one GET of the outbox. The pod responds to it after
// one statfs call and one walk of the targets' directories.
const outboxTimeout = 30 * time.Second

// outboxURL returns the URL of a path on a reservation's outbox pod, through
// the outbox pod's Service <reservation>-outbox.
func outboxURL(namespace, reservation, path string) *url.URL {
	return &url.URL{Scheme: "http", Host: reservation + "-outbox." + namespace + ".svc:" + strconv.Itoa(outbox.Port), Path: path}
}

// outboxOf returns the free space and the frames of a reservation's
// outbox.
func (o *operator) outboxOf(ctx context.Context, namespace, reservation string) (outbox.ContentsResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, outboxTimeout)
	defer cancel()
	var contents outbox.ContentsResponse
	request := (&http.Request{Method: http.MethodGet, URL: outboxURL(namespace, reservation, outbox.PathOutbox), Header: http.Header{}}).WithContext(ctx)
	response, err := o.peerClient.Do(request)
	if err != nil {
		return contents, fmt.Errorf("requesting the outbox of the outbox pod of %s: %w", reservation, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		line, _ := io.ReadAll(io.LimitReader(response.Body, 512))
		return contents, fmt.Errorf("the outbox pod of %s responded %s: %s", reservation, response.Status, line)
	}
	if err := json.NewDecoder(response.Body).Decode(&contents); err != nil {
		return contents, fmt.Errorf("decoding the outbox response of the outbox pod of %s: %w", reservation, err)
	}
	return contents, nil
}
