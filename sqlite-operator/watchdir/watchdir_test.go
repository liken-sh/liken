package watchdir

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestRunSeesEveryKindOfChange(t *testing.T) {
	dir := t.TempDir()
	loads := make(chan struct{}, 100)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, dir, func() { loads <- struct{}{} }) }()
	wait := func(what string) {
		t.Helper()
		select {
		case <-loads:
		case err := <-done:
			t.Fatalf("the watch ended before %s: %v", what, err)
		case <-time.After(10 * time.Second):
			t.Fatalf("no call after %s", what)
		}
		for len(loads) > 0 { // One change can make several events.
			<-loads
		}
	}
	wait("the start")
	one, two := filepath.Join(dir, "one"), filepath.Join(dir, "two")
	for _, step := range []struct {
		name string
		do   func() error
	}{
		{"a write", func() error { return os.WriteFile(one, []byte("1"), 0o600) }},
		{"a rename", func() error { return os.Rename(one, two) }},
		{"a move out of the directory", func() error { return os.Rename(two, filepath.Join(t.TempDir(), "two")) }},
	} {
		if err := step.do(); err != nil {
			t.Fatal(err)
		}
		wait(step.name)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestAWatchThatCannotGoOn(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		during     func(dir string) error // nil for a directory that is not there
	}{
		{"no directory", "watching", nil},
		{"deleted", "lost the watch", os.Remove},
		{"moved", "lost the watch", func(dir string) error { return os.Rename(dir, dir+".old") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			dir := filepath.Join(t.TempDir(), "tls")
			if tc.during != nil {
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			err := Run(ctx, dir, func() {
				if err := tc.during(dir); err != nil {
					t.Error(err)
				}
			})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want an error with %q", err, tc.want)
			}
		})
	}
}

func TestExplain(t *testing.T) {
	other := errors.New("another error")
	for _, tc := range []struct {
		name    string
		in      error
		says    string
		is, not error
	}{
		{"too many watches", unix.ENOSPC, "max_user_watches", nil, unix.ENOSPC},
		{"too many instances", unix.EMFILE, "max_user_instances", unix.EMFILE, nil},
		{"something else", other, "another error", other, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Explain(tc.in)
			if !strings.Contains(got.Error(), tc.says) || tc.is != nil && !errors.Is(got, tc.is) || tc.not != nil && errors.Is(got, tc.not) {
				t.Errorf("got %q", got)
			}
		})
	}
}
