// Package pod answers the kubectl plugin inside a pod. It opens the copy so
// that nothing can write to it, also when the process runs as root.
package pod

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/liken-sh/liken/sqlite-operator/notify"
	"github.com/liken-sh/liken/sqlite-operator/reads"
	"github.com/liken-sh/liken/sqlite-operator/store"
)

// Places says where the copies are.
type Places struct {
	Keeper string // the only copy in a keeper's pod
	Copies string // the directory of the agent's copies, by the UID
	// Agent is notify.New, unless a test has a fake agent.
	Agent func(socket string) *notify.Client
}

// Serve answers the request on in. It ends early when in does, because then
// the plugin is gone, and an open read keeps the log of the copy from
// becoming shorter.
func (p Places) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	lines := bufio.NewReader(io.LimitReader(in, reads.MaxRequest))
	line, err := lines.ReadBytes('\n')
	if err != nil {
		return fmt.Errorf("reading the request of the plugin, which is one line of at most %d bytes: %w", reads.MaxRequest, err)
	}
	var r reads.Request
	if err := json.Unmarshal(line, &r); err != nil {
		return fmt.Errorf("reading the request of the plugin: %w", err)
	}
	ctx, gone := context.WithCancelCause(ctx)
	defer gone(nil)
	go func() {
		io.Copy(io.Discard, in)
		gone(errors.New("the plugin went away"))
	}()
	answered := make(chan error, 1)
	go func() { answered <- p.answer(ctx, r, out) }()
	select {
	case err = <-answered:
	case <-ctx.Done():
		// A write to an output that nobody reads does not end with ctx. The
		// process ends after this, and its open read with it.
		select {
		case err = <-answered:
		case <-time.After(time.Second):
			return context.Cause(ctx)
		}
	}
	if err != nil && ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return err
}

func (p Places) answer(ctx context.Context, r reads.Request, out io.Writer) error {
	dir := p.Keeper
	if r.UID != "" {
		if len(validation.IsDNS1123Label(r.UID)) != 0 {
			return fmt.Errorf("%q is not the UID of a Database", r.UID)
		}
		dir = filepath.Join(p.Copies, r.UID)
	}
	if _, err := store.Look(dir); err != nil {
		return notReady(err)
	}
	if r.CatchUp {
		ctx, cancel := context.WithTimeout(ctx, reads.CatchUpFor)
		defer cancel()
		if err := p.Agent(filepath.Join(dir, "notify.sock")).CatchUp(ctx); err != nil {
			return fmt.Errorf("this copy did not catch up with the other nodes within %s, and with --catch-up=false you read what it has now: %w", reads.CatchUpFor, err)
		}
	}
	seal := func(ctx context.Context) (bool, error) { return p.Agent(filepath.Join(dir, "notify.sock")).Seal(ctx) }
	var err error
	buffered := bufio.NewWriterSize(out, 64<<10)
	if r.Backup {
		err = backup(ctx, dir, seal, buffered)
	} else {
		err = query(ctx, dir, r.Query, buffered)
	}
	if err != nil {
		return err
	}
	return buffered.Flush()
}

// notReady explains an error of the store about the files of the copy. They can
// be missing while the agent makes the copy.
func notReady(err error) error {
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("this node has no copy that is ready to read: %w", err)
	}
	return fmt.Errorf("opening the copy: %w", err)
}

func send(out io.Writer, line reads.Line) error {
	e := json.NewEncoder(out)
	e.SetEscapeHTML(false)
	return e.Encode(line)
}
