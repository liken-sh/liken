package main

// The request for the sound of a Source, and what its failures mean to a
// person with an instrument.

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/liken-sh/liken/kubernetes/podtls"
)

// audioAccess is how the tuner and the chord finder reach audio-api. directory has the token and
// the certificate authority, and the kubelet replaces both.
type audioAccess struct {
	transport http.RoundTripper
	directory string
}

// newAudioAccess connects through dial.
func newAudioAccess(directory string, dial dialer) audioAccess {
	trust := podtls.TrustFiles(filepath.Join(directory, audioAuthorityFile))
	return audioAccess{directory: directory, transport: &http.Transport{
		DialContext:         dial,
		TLSClientConfig:     podtls.DefaultSettings().ClientConfig(nil, trust, ""),
		TLSHandshakeTimeout: 5 * time.Second,
		DisableKeepAlives:   true,
	}}
}

func clusterAudio() audioAccess {
	return newAudioAccess(audioAccessDir, (&net.Dialer{Timeout: 5 * time.Second}).DialContext)
}

// unheard is why there is no sound. because ends a sentence on the screen, and
// the error is for the log.
type unheard struct {
	because string
	error
}

func (u unheard) Unwrap() error { return u.error }

// reasonOf returns the end of the sentence on the screen for any error.
func reasonOf(err error) string {
	var known unheard
	if errors.As(err, &known) {
		return known.because
	}
	return "audio-api doesn't answer"
}

// errNoAccess is a refusal that ends when the operator has written the role of
// the tuners.
var errNoAccess = errors.New("the ServiceAccount has no access")

// problem is an RFC 9457 document.
type problem struct {
	Type   string `json:"type"`
	Title  string `json:"title"`
	Detail string `json:"detail"`
}

// open asks for the sound of a Source as an endless WAVE stream.
func (a audioAccess) open(ctx context.Context, source string) (io.ReadCloser, error) {
	if _, err := podtls.TrustFiles(filepath.Join(a.directory, audioAuthorityFile))(); err != nil {
		return nil, unheard{"audio-api isn't there. Install audio-operator, or update it", err}
	}
	token, err := os.ReadFile(filepath.Join(a.directory, audioTokenFile))
	if err != nil {
		return nil, unheard{"this pod has no token for audio-api", err}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, audioAPIAddress+"/v1/audio/sources/"+url.PathEscape(source)+"/audio.wav", nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	response, err := a.transport.RoundTrip(request)
	if err != nil {
		if untrusted(err) {
			return nil, unheard{"audio-api has a certificate that this pod doesn't trust", err}
		}
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		defer func() { _ = response.Body.Close() }()
		return nil, refusedSound(source, response)
	}
	return response.Body, nil
}

// untrusted reports whether the certificate of the server is the cause of an
// error.
func untrusted(err error) bool {
	var authority x509.UnknownAuthorityError
	var host x509.HostnameError
	var invalid x509.CertificateInvalidError
	return errors.As(err, &authority) || errors.As(err, &host) || errors.As(err, &invalid)
}

// refusedSound explains an answer without sound.
func refusedSound(source string, response *http.Response) error {
	var told problem
	body, _ := io.ReadAll(io.LimitReader(response.Body, maxLine))
	_ = json.Unmarshal(body, &told)
	detail := told.Detail
	if detail == "" {
		detail = response.Status
	}
	err := fmt.Errorf("audio-api answered the request for the Source %s with %s: %s", source, response.Status, detail)
	because := "audio-api refused: " + detail
	switch status := response.StatusCode; {
	case status == http.StatusUnauthorized:
		because = "audio-api doesn't accept the token of this pod"
	case status == http.StatusForbidden:
		because = "recording-operator hasn't given it access to the sound yet"
		err = fmt.Errorf("%w: %w", errNoAccess, err)
	case status == http.StatusNotFound || status == http.StatusConflict:
		because = "it is away. Turn it on and check its USB cable"
	case strings.HasSuffix(told.Type, "/capture-busy"):
		because = "too many programs listen on its machine already. Stop one, or raise CAPTURE_TAPS of audio-operator"
	}
	return unheard{because, err}
}
