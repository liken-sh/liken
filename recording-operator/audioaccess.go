package main

// The request for the sound of a Source.

import (
	"context"
	"encoding/json"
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

// audioAccess is how the chord finder reaches audio-api. directory has the token and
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

// problem is an RFC 9457 document.
type problem struct {
	Detail string `json:"detail"`
}

// open asks for the sound of a Source as an endless WAVE stream.
func (a audioAccess) open(ctx context.Context, source string) (io.ReadCloser, error) {
	if _, err := podtls.TrustFiles(filepath.Join(a.directory, audioAuthorityFile))(); err != nil {
		return nil, err
	}
	token, err := os.ReadFile(filepath.Join(a.directory, audioTokenFile))
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, audioAPIAddress+"/v1/audio/sources/"+url.PathEscape(source)+"/audio.wav", nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	response, err := a.transport.RoundTrip(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		defer func() { _ = response.Body.Close() }()
		return nil, refusedSound(source, response)
	}
	return response.Body, nil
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
	return fmt.Errorf("audio-api answered the request for the Source %s with %s: %s", source, response.Status, detail)
}
