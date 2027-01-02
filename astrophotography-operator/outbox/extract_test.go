package outbox

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	platesolver "github.com/liken-sh/liken/celestial/plate-solver/client"
	"github.com/liken-sh/liken/celestial/plate-solver/client/clienttest"
)

const centeringFrame = "east-main/east-tonight/_centering/0f3a.fits"

// pod is an outbox pod: an outbox in a temporary directory, and a fake
// plate-solver beside it.
type pod struct {
	extractor Extractor
	solver    *clienttest.Server
}

func newPod(t *testing.T) pod {
	t.Helper()
	solver := clienttest.Start(t)
	return pod{extractor: Extractor{Outbox: t.TempDir(), PlateSolver: solver.Client()}, solver: solver}
}

// put creates an empty file in the outbox. Nothing here reads a frame,
// because the fake answers without one.
func (p pod) put(t *testing.T, path string) {
	t.Helper()
	full := filepath.Join(p.extractor.Outbox, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		t.Fatalf("creating the directory of %s: %v", path, err)
	}
	if err := os.WriteFile(full, nil, 0o600); err != nil {
		t.Fatalf("writing %s: %v", path, err)
	}
}

func TestExtractAsksForTheFrameAndReturnsItsStars(t *testing.T) {
	p := newPod(t)
	answer := clienttest.Answers().Stars
	var asked platesolver.StarsQuestion
	p.solver.OnStars(func(q platesolver.StarsQuestion) (platesolver.StarsAnswer, error) {
		asked = q
		return answer, nil
	})
	got, err := p.extractor.Extract(t.Context(), ExtractRequest{Frame: centeringFrame})
	want := ExtractResponse{Width: answer.Width, Height: answer.Height, Found: answer.Found, Stars: answer.Stars, MedianFWHM: answer.MedianFWHM}
	if err != nil || !reflect.DeepEqual(got, want) || asked.Frame != centeringFrame {
		t.Errorf("Extract = %+v, %v after the question %+v, want the stars of plate-solver for %s", got, err, asked, centeringFrame)
	}
}

// The outbox pod asks only for a path in the outbox's layout.
func TestAPathThatIsNoFrameIsRefused(t *testing.T) {
	cases := []struct{ name, frame string }{
		{"a path outside the outbox", "../../etc/passwd.fits"},
		{"a file that is not a frame", "east-main/notes.txt"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := newPod(t).extractor.Extract(t.Context(), ExtractRequest{Frame: c.frame}); !errors.Is(err, ErrBadRequest) {
				t.Errorf("Extract returned %v, want %v", err, ErrBadRequest)
			}
		})
	}
}

func TestTheOutboxPodModeRefusesWhatItDoesNotTake(t *testing.T) {
	cases := [][]string{{"--no-such-flag"}, {"extra"}}
	for _, args := range cases {
		if _, err := ParseOptions(args, io.Discard); err == nil {
			t.Errorf("ParseOptions(%q) returned no error, want one", args)
		}
	}
}
