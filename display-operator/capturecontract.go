package main

// The contract between the API and the capture server of a node, which
// is a program of its own, in Rust, in capture/. The API alone reads the
// public request. It sends the capture server one JSON request with every
// default filled in. The capture server refuses a field that it does not
// know, and checks each limit again.
//
// The files in testdata/capture/ hold the cases of the contract, and the
// tests of both programs read them: requests/ has a public request with
// the JSON request it becomes, refused/ has requests that the capture
// server refuses, and answers/ has the answer of the capture server to
// the API with the answer of the API to its client.

import (
	"encoding/json"
	"net/http"
	"net/url"
	"time"
)

// The paths of the capture server.
const (
	sidecarCapturePath = "/capture"
	sidecarScreensPath = "/screens/"
	percentUnit        = "percent"
	pixelUnit          = "pixel"
)

// captureRequest is the body of a POST to sidecarCapturePath. The framerate is
// there for a clip or a stream, and the quality for a format with JPEG
// pictures.
type captureRequest struct {
	Connector    string         `json:"connector"`
	Format       string         `json:"format"`
	BeginSeconds float64        `json:"beginSeconds"`
	EndSeconds   *float64       `json:"endSeconds,omitempty"`
	Region       *captureRegion `json:"region,omitempty"`
	Width        int            `json:"width,omitempty"`
	Height       int            `json:"height,omitempty"`
	Framerate    int            `json:"framerate,omitempty"`
	Quality      int            `json:"quality,omitempty"`
}

type captureRegion struct {
	Unit   string  `json:"unit"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// newCaptureRequest returns the request for a parsed query. The
// compositor names its outputs by connector, so the request does too.
func newCaptureRequest(connector, mediaType string, chosen captureSelection) captureRequest {
	request := captureRequest{
		Connector:    connector,
		Format:       formExtension(mediaType),
		BeginSeconds: chosen.Time.Begin,
		Width:        chosen.Width,
		Height:       chosen.Height,
		Framerate:    chosen.Framerate,
		Quality:      chosen.Quality,
	}
	if chosen.Time.HasEnd {
		request.EndSeconds = &chosen.Time.End
	}
	if box := chosen.Region; box != nil {
		unit := pixelUnit
		if box.Percent {
			unit = percentUnit
		}
		request.Region = &captureRegion{Unit: unit, X: box.X, Y: box.Y, Width: box.W, Height: box.H}
	}
	return request
}

// sidecarScreenPath is the path of the answer about one screen.
func sidecarScreenPath(connector string) string {
	return sidecarScreensPath + url.PathEscape(connector)
}

// screenFacts is what the capture server says about a screen: its size,
// scale, and refresh rate as the compositor reports them, the codecs of a
// default clip, and the filter graph that the node encodes with.
type screenFacts struct {
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	Scale      int    `json:"scale"`
	Refresh    int    `json:"refresh"`
	Codecs     string `json:"codecs"`
	Conversion string `json:"conversion"`
}

// captureFailure is the body of every response of the capture server
// that is not a 200. Until is the Unix time of the end of the running
// capture, for the reason Busy. It is absent when that capture lasts
// until its client closes.
type captureFailure struct {
	Reason  string `json:"reason"`
	Message string `json:"message"`
	Until   *int64 `json:"untilUnixSeconds"`
}

// The reasons of a captureFailure.
const (
	notFoundReason              = "NotFound"
	invalidReason               = "Invalid"
	busyReason                  = "Busy"
	compositorUnavailableReason = "CompositorUnavailable"
	captureDeniedReason         = "CaptureDenied"
	encoderFailedReason         = "EncoderFailed"
)

// faultOf returns the fault that the caller of the API gets for a
// failure, and false for a body that is not a failure of the contract.
func faultOf(body []byte) (*fault, bool) {
	var failure captureFailure
	if err := json.Unmarshal(body, &failure); err != nil {
		return nil, false
	}
	switch failure.Reason {
	case notFoundReason:
		return notFound(failure.Message), true
	case invalidReason:
		return badRequest(failure.Message), true
	case busyReason:
		until := " until its client closes"
		if failure.Until != nil {
			until = " until " + time.Unix(*failure.Until, 0).UTC().Format(time.RFC3339)
		}
		return unavailable(problemCaptureBusy, failure.Message+until), true
	case compositorUnavailableReason:
		return unavailable(problemNoNode, failure.Message), true
	case captureDeniedReason:
		return captureDenied(failure.Message), true
	case encoderFailedReason:
		return newFault(http.StatusInternalServerError, problemEncoderFailed, failure.Message), true
	}
	return nil, false
}
