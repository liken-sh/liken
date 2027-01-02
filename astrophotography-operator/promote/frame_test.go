package promote

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A frame that the driver still writes is incomplete, and promotion looks at
// it again later. Each of these files fails for another reason, which the
// report of the Job names, so none of them may count as incomplete.
func TestAFileThatIsNoFrameIsNotAnIncompleteOne(t *testing.T) {
	directory := t.TempDir()
	noSize := filepath.Join(directory, "no-size.fits")
	header := "SIMPLE  =                    T"
	header += strings.Repeat(" ", 80-len(header)) + "END"
	if err := os.WriteFile(noSize, []byte(header+strings.Repeat(" ", 2880-len(header))), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct{ name, file, want string }{
		{"a file that is gone", filepath.Join(directory, "gone.fits"), "no such file"},
		{"a directory", directory, "is a directory"},
		{"a header without a size", noSize, "no BITPIX or NAXIS"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := readFrame(c.file)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("readFrame = %v, want an error with %q", err, c.want)
			}
			if unfinished := incomplete(""); errors.As(err, &unfinished) {
				t.Errorf("readFrame = %v, want an error that isn't incomplete", err)
			}
		})
	}
}
