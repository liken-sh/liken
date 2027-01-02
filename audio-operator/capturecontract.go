package main

// The contract between the API and the capture server of a node, which
// is a program of its own, in Rust, in capture/. The API alone reads the
// public request. It sends the capture server one JSON request, and the
// capture server refuses a field that it does not know and checks each
// limit again.
//
// The files in testdata/capture/ have the cases of the contract, and the
// tests of both programs read them: requests/ has a public query with the
// JSON request it becomes, refused/ has requests that the capture server
// refuses, and answers/ has the answer of the capture server to the API
// with the answer of the API to its client.

import (
	"encoding/json"
	"net/http"
	"net/url"
)

// The paths of the capture server. The one of a node ends with the
// node's direction and its name.
const (
	captureRequestPath = "/capture"
	captureNodesPath   = "/nodes/"
)

// captureRequest is the body of a POST to captureRequestPath. Node is the
// node.name that PipeWire has for the endpoint. Bitrate is there when the
// caller gave one, and only for Opus.
type captureRequest struct {
	Node         string      `json:"node"`
	Direction    pwDirection `json:"direction"`
	Format       string      `json:"format"`
	BeginSeconds float64     `json:"beginSeconds"`
	EndSeconds   *float64    `json:"endSeconds,omitempty"`
	Bitrate      int         `json:"bitrate,omitempty"`
}

func newCaptureRequest(resource, node string, form representation, query captureQuery) captureRequest {
	request := captureRequest{
		Node:         node,
		Direction:    directionOf(resource),
		Format:       form.Extension,
		BeginSeconds: query.Span.Begin.Seconds(),
		Bitrate:      query.Bitrate,
	}
	if query.Span.Ended {
		end := query.Span.End.Seconds()
		request.EndSeconds = &end
	}
	return request
}

// directionOf returns the direction of the nodes of a resource.
func directionOf(resource string) pwDirection {
	if resource == "sources" {
		return directionSource
	}
	return directionSink
}

// captureNodePath is the path of the answer about one node.
func captureNodePath(resource, node string) string {
	return captureNodesPath + string(directionOf(resource)) + "/" + url.PathEscape(node)
}

// captureFormat is the answer about a node: the rate and the channel
// count that a tap on it records at.
type captureFormat struct {
	Rate     int `json:"rate"`
	Channels int `json:"channels"`
}

// captureFailure is the body of every response of the capture server
// that is not a 200.
type captureFailure struct {
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

// failureAnswers has the status and the problem type that the caller of
// the API gets for each reason of a captureFailure.
var failureAnswers = map[string]struct {
	status int
	kind   string
}{
	"NoSuchNode":          {http.StatusNotFound, problemNoNode},
	"Invalid":             {http.StatusBadRequest, problemBlank},
	"Busy":                {http.StatusServiceUnavailable, problemCaptureBusy},
	"PipeWireUnavailable": {http.StatusServiceUnavailable, problemBlank},
	"WrongTarget":         {http.StatusInternalServerError, problemWrongTarget},
	"EncoderFailed":       {http.StatusServiceUnavailable, problemBlank},
}

// readFailure returns false for a body that is not a failure of the
// contract.
func readFailure(body []byte) (captureFailure, bool) {
	var failure captureFailure
	if err := json.Unmarshal(body, &failure); err != nil {
		return captureFailure{}, false
	}
	_, known := failureAnswers[failure.Reason]
	return failure, known
}
