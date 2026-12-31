package main

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
)

func TestTheArgumentsOfATuner(t *testing.T) {
	t.Parallel()
	want := tunerWish{source: sourceName, channels: []tunerInput{{4, "trumpet"}, {11, "a=b"}}}
	arguments := soundArguments(tunerCommand, want)
	got, err := readSoundArguments(tunerCommand, arguments[1:])
	if err != nil || arguments[0] != tunerCommand || !reflect.DeepEqual(got, want) {
		t.Errorf("%q became %+v with the error %v, want %+v", arguments, got, err, want)
	}
	for _, bad := range []string{"", "--source a", "--channel 1=kick", "--source a --channel 0=kick", "--source a --channel kick", "--source a --channel 1=", "--source a --channel 1=kick more", "--volume 3"} {
		if _, err := readSoundArguments(tunerCommand, strings.Fields(bad)); err == nil {
			t.Errorf("the tuner accepts the arguments %q", bad)
		}
	}
}

// tunerStream is what one reader of a tuner gets.
type tunerStream struct {
	mu    sync.Mutex
	lines []string
	leave func()
}

func (s *tunerStream) since(first int) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.lines[first:]...)
}

// joinTuner reads the stream of a tuner until the reader leaves.
func joinTuner(t *testing.T, p *tunerProgram) *tunerStream {
	t.Helper()
	listener := newPipeListener()
	server := &http.Server{Handler: p}
	go func() { _ = server.Serve(listener) }()
	client := &http.Client{Transport: &http.Transport{DialContext: listener.dial, DisableKeepAlives: true}}
	ctx, cancel := context.WithCancel(t.Context())
	s := &tunerStream{leave: cancel}
	t.Cleanup(func() { cancel(); _ = server.Close() })
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://tuner/state", nil)
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("asking the tuner: %v", err)
	}
	go func() {
		defer func() { _ = response.Body.Close() }()
		for scanner := bufio.NewScanner(response.Body); scanner.Scan(); {
			s.mu.Lock()
			s.lines = append(s.lines, scanner.Text())
			s.mu.Unlock()
		}
	}()
	return s
}

func newTestTuner(t *testing.T, audio *fakeAudio) *tunerProgram {
	t.Helper()
	return newTunerProgram(t.Context(), vocalWish(), audio.access(), func(string) {})
}

// control drops a pitch that is older than 300 ms, so a note that doesn't change
// still needs its lines.
func TestATunerRepeatsAHeldNote(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		audio := newFakeAudio(t)
		audio.plays(vocal, sine(220, -20))
		s := joinTuner(t, newTestTuner(t, audio))
		wait(second)
		first := len(s.since(0))
		wait(2 * second)
		lines := s.since(first)
		if len(lines) < 38 || len(lines) > 42 {
			t.Errorf("%d lines in two seconds of a held note, want one each 50 ms", len(lines))
		}
		for _, line := range lines {
			if state, err := readTunerState([]byte(line)); err != nil || state.State != tunerListening || !state.Plays || state.Channels[0].Hertz != 0 || apart(state.Channels[1].Hertz, 220) > 1 {
				t.Fatalf("the line is %s with the error %v, want the vocal at 220 Hz", line, err)
			}
		}
	})
}

// A machine whose clock is wrong would send a wrong time. The lines have none.
func TestTheLinesOfAQuietRoomAreAllTheSame(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := joinTuner(t, newTestTuner(t, newFakeAudio(t)))
		wait(second / 2)
		first := len(s.since(0))
		wait(20 * second)
		lines := s.since(first - 1)
		if len(lines) < 20 || len(lines) > 22 {
			t.Errorf("%d lines in 20 quiet seconds, want one each second", len(lines))
		}
		want := `{"source":"` + sourceName + `","state":"listening","channels":[{"number":1,"name":"kick"},{"number":11,"name":"vocal"}]}`
		for _, line := range lines {
			if line != want {
				t.Fatalf("the line is %s, want %s", line, want)
			}
		}
	})
}

// Each connection to audio-api takes one of the few taps of the machine.
func TestATunerHearsTheRoomOnlyForAReader(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		audio := newFakeAudio(t)
		p := newTestTuner(t, audio)
		expect := func(open, asked int) {
			t.Helper()
			wait(second)
			if gotOpen, gotAsked := audio.streams(); gotOpen != open || gotAsked != asked {
				t.Errorf("%d streams are open after %d requests, want %d after %d", gotOpen, gotAsked, open, asked)
			}
		}
		expect(0, 0)
		first, second := joinTuner(t, p), joinTuner(t, p)
		expect(1, 1)
		first.leave()
		expect(1, 1)
		second.leave()
		expect(0, 1)
		joinTuner(t, p)
		expect(1, 2)
	})
}

func TestWhatATunerServes(t *testing.T) {
	t.Parallel()
	p := newTestTuner(t, &fakeAudio{})
	for _, c := range []struct {
		method, path string
		want         int
	}{{"GET", "/", http.StatusNotFound}, {"GET", "/audio.wav", http.StatusNotFound}, {"POST", "/state", http.StatusMethodNotAllowed}} {
		answer := httptest.NewRecorder()
		p.ServeHTTP(answer, httptest.NewRequest(c.method, c.path, nil))
		if answer.Code != c.want {
			t.Errorf("%s %s answers %d, want %d", c.method, c.path, answer.Code, c.want)
		}
	}
}

func TestATunerEndsWithItsProcess(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		audio := newFakeAudio(t)
		ctx, cancel := context.WithCancel(t.Context())
		p := newTunerProgram(ctx, vocalWish(), audio.access(), func(string) {})
		done := make(chan error, 1)
		listener := newPipeListener()
		go func() { done <- p.serve(listener) }()
		client := &http.Client{Transport: &http.Transport{DialContext: listener.dial}}
		response, err := client.Get("http://tuner/state")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = response.Body.Close() }()
		wait(second)
		cancel()
		synctest.Wait()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("the tuner ended with %v, want no error", err)
			}
		default:
			t.Error("the tuner still runs")
		}
		if open, _ := audio.streams(); open != 0 {
			t.Errorf("%d streams are still open", open)
		}
	})
}

func TestALineThatNobodyCanDraw(t *testing.T) {
	t.Parallel()
	for _, line := range []string{"", "<!DOCTYPE html>", `{}`, `{"state":"ready"}`, `{"state":"listening","channels":[{"number":1,"name":"kick","hertz":-5}]}`, `{"state":"listening","channels":[{"number":1,"name":"kick","hertz":1e300}]}`} {
		if state, err := readTunerState([]byte(line)); err == nil {
			t.Errorf("the line %q became %+v, want an error", line, state)
		}
	}
}
