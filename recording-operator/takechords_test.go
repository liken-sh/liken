package main

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// takenChords asks a chord finder about a take in this outbox.
func takenChords(t *testing.T, outbox, query string) (int, string) {
	t.Helper()
	status, body := 0, ""
	synctest.Test(t, func(t *testing.T) {
		p := newChordsProgram(t.Context(), tunerWish{outbox: outbox}, audioAccess{}, nil, func(line string) { t.Log(line) })
		request, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://finder/chords?"+query, nil)
		response, err := apiservertest.Start(t, p).RoundTrip(request)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = response.Body.Close() }()
		text, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		status, body = response.StatusCode, string(text)
	})
	return status, body
}

// chordSeconds is 8 beats of a tempo whose beats don't fall on the tenths of a second that an ear
// knows.
const chordSeconds = 4.12

func unevenPiano(seconds float64) float64 {
	return lowPiano(math.Mod(seconds, 2) + 2*math.Floor(seconds/chordSeconds))
}

// outboxWith has the files of a session as a recorder leaves them.
func outboxWith(t *testing.T, seconds float64, tracks ...string) string {
	t.Helper()
	outbox := t.TempDir()
	s := &archivedSession{root: outbox, rate: 16000, frames: int64(seconds * 16000)}
	if err := os.MkdirAll(s.path(""), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range tracks {
		s.track(t, name, unevenPiano)
	}
	if err := os.Rename(s.path(""), filepath.Join(outbox, recordingUID)); err != nil {
		t.Fatal(err)
	}
	return outbox
}

const wholeTake = "recording=" + recordingUID + "&track=left&track=right&rate=16000&from=65920&frames=395520"

// The take begins with the second chord of the files, and has six.
func TestTheChordFinderHearsATakeInTheOutbox(t *testing.T) {
	if testing.Short() {
		t.Skip("computes for a minute under the race detector")
	}
	t.Parallel()
	outbox := outboxWith(t, 30, "left", "right")
	for name, grid := range map[string]string{"without a grid": "", "with a grid": "&beat=0&beatFrames=8240&beats=4"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			status, body := takenChords(t, outbox, wholeTake+grid)
			var heard takeAnswer
			if err := json.Unmarshal([]byte(body), &heard); err != nil || status != http.StatusOK {
				t.Fatalf("the answer is %d %s (%v)", status, body, err)
			}
			var got []string
			for _, chord := range heard.Chords {
				if chord.Name == "" {
					continue
				}
				got = append(got, fmt.Sprintf("%s@%.0f", chord.Name, float64(chord.From)/8240))
				// With a grid, a chord begins on a beat, and otherwise near to it.
				near := 0.3
				if grid != "" {
					near = 0.0001
				}
				if off := math.Abs(math.Remainder(float64(chord.From), 8240)) / 16000; off > near {
					t.Errorf("%s begins at the frame %d, which is %.3f s from a beat", chord.Name, chord.From, off)
				}
				if chord.From < 65920 || chord.From+chord.Frames > 65920+395520 {
					t.Errorf("%+v is outside of the take", chord)
				}
			}
			if want := "D@8 Em@16 C@24 G@32 D@40 Em@48"; strings.Join(got, " ") != want {
				t.Errorf("the chords are %q, want %q", strings.Join(got, " "), want)
			}
		})
	}
}

func TestWhatTheChordFinderCannotHear(t *testing.T) {
	t.Parallel()
	outbox := outboxWith(t, 2, "left", "right")
	secret := filepath.Join(t.TempDir(), "secret.wav")
	if err := os.WriteFile(secret, []byte("RIFF"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(outbox, recordingUID, "link.wav")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(secret), filepath.Join(outbox, "elsewhere")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(outbox, recordingUID, "pipe.wav"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(outbox, recordingUID, "directory.wav"), 0o755); err != nil {
		t.Fatal(err)
	}
	with := func(old, new string) string {
		return strings.Replace("recording="+recordingUID+"&track=left&rate=16000&from=0&frames=16000", old, new, 1)
	}
	for name, test := range map[string]struct {
		outbox, query string
		status        int
		says          string
	}{
		"no outbox":                  {"", with("", ""), http.StatusNotFound, "spec.layers"},
		"another session":            {outbox, with(recordingUID, "0000"), http.StatusNotFound, "0000"},
		"a track that isn't there":   {outbox, with("track=left", "track=banjo"), http.StatusNotFound, "banjo.wav"},
		"another rate":               {outbox, with("16000", "48000"), http.StatusNotFound, "left.wav"},
		"sound that isn't there yet": {outbox, with("frames=16000", "frames=99000"), http.StatusServiceUnavailable, "doesn't have all"},
		"a path for a session":       {outbox, with(recordingUID, ".."), http.StatusBadRequest, "recording"},
		"a path for a track":         {outbox, with("left", "..%2Fleft"), http.StatusBadRequest, "track"},
		"a link out of the session":  {outbox, with("left", "link"), http.StatusServiceUnavailable, "link.wav"},
		"a link out of the outbox":   {outbox, strings.Replace(with(recordingUID, "elsewhere"), "left", "secret", 1), http.StatusServiceUnavailable, "elsewhere"},
		"a named pipe":               {outbox, with("left", "pipe"), http.StatusNotFound, "pipe.wav"},
		"a directory":                {outbox, with("left", "directory"), http.StatusNotFound, "directory.wav"},
		"no track":                   {outbox, with("track=left&", ""), http.StatusBadRequest, "track"},
		"no length":                  {outbox, with("&frames=16000", ""), http.StatusBadRequest, "frames"},
		"no rate":                    {outbox, with("rate=16000", "rate=9"), http.StatusBadRequest, "rate"},
		"half a grid":                {outbox, with("", "beats=4&"), http.StatusBadRequest, "beatFrames"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if status, body := takenChords(t, test.outbox, test.query); status != test.status || !strings.Contains(body, test.says) {
				t.Errorf("the answer is %d %q, want %d and a word about %q", status, body, test.status, test.says)
			}
		})
	}
}

// The ear isn't sure for a moment at many changes. That is no chord of its own.
func TestAMomentWithoutASureNameIsLeftOut(t *testing.T) {
	t.Parallel()
	const second = 16000
	heard := []placedName{{"Am", 0, 2 * second}, {"", 2 * second, second / 2}, {"F", 5 * second / 2, second}, {"", 4 * second, second}, {"C", 5 * second, second / 2}}
	var got []string
	for _, each := range settledChords(heard, second) {
		got = append(got, fmt.Sprintf("%s@%g", each.Name, float64(each.From)/second))
	}
	if want := "Am@0 F@2.5 @4 C@5"; strings.Join(got, " ") != want {
		t.Errorf("the chords are %q, want %q", got, want)
	}
}
