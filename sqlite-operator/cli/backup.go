package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/ncruces/go-sqlite3"
	"golang.org/x/term"

	"github.com/liken-sh/liken/sqlite-operator/reads"
)

func runBackup(ctx context.Context, c *cluster, o options, stdout io.Writer) error {
	if o.File == "" && isTerminal(stdout) {
		return errors.New("a backup is a binary file: name it with -f, or redirect the standard output")
	}
	if info, err := os.Stat(o.File); err == nil && info.IsDir() {
		return fmt.Errorf("%s is a directory: give -f the name of a file", o.File)
	}
	uid, err := c.uidOf(ctx, o.Database)
	if err != nil {
		return err
	}
	at, err := c.placeOf(ctx, uid, o.Node)
	if err != nil {
		return err
	}
	to := func(w io.Writer) error { return c.backup(ctx, at, o.CatchUp, w) }
	if o.File == "" {
		if err := to(stdout); err != nil {
			return fmt.Errorf("what was written is not a complete backup: %w", err)
		}
		return nil
	}
	if err := whole(o.File, to); err != nil {
		return err
	}
	fmt.Fprintf(c.stderr, "Wrote %s from the copy of the node %s\n", o.File, at.Node)
	return nil
}

// whole gives the file its name only when write succeeded and SQLite found no
// fault in it. Until then, the old file with that name stays.
func whole(name string, write func(io.Writer) error) (err error) {
	part, err := os.CreateTemp(filepath.Dir(name), "."+filepath.Base(name)+".partial-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			part.Close()
			os.Remove(part.Name())
		}
	}()
	if err := write(part); err != nil {
		return err
	}
	if err := errors.Join(part.Sync(), part.Close()); err != nil {
		return fmt.Errorf("writing %s: %w", name, err)
	}
	if err := integrity(part.Name()); err != nil {
		return fmt.Errorf("the copy or the backup of it is damaged or cannot be read, so %s was not written: %w", name, err)
	}
	if err := os.Rename(part.Name(), name); err != nil {
		return err
	}
	return syncDir(filepath.Dir(name))
}

// syncDir puts the new name on the disk. Some file systems of a network cannot
// do that, and the file itself is written then.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	if err := d.Sync(); err != nil && !errors.Is(err, syscall.EINVAL) && !errors.Is(err, errors.ErrUnsupported) {
		return fmt.Errorf("the backup is written, and a power cut now could lose its name: %w", err)
	}
	return nil
}

func integrity(name string) error {
	path, err := filepath.Abs(name)
	if err != nil {
		return err
	}
	uri := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro"}
	db, err := sqlite3.Open(uri.String())
	if err != nil {
		return err
	}
	defer db.Close()
	stmt, _, err := db.Prepare(`PRAGMA integrity_check(1)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	found := "SQLite gave no result"
	if stmt.Step() {
		found = stmt.ColumnText(0)
	}
	if err := stmt.Err(); err != nil {
		return err
	}
	if found != "ok" {
		return errors.New(found)
	}
	return nil
}

func (c *cluster) backup(ctx context.Context, at place, catchUp bool, to io.Writer) error {
	return c.read(ctx, at, reads.Request{Backup: true, CatchUp: catchUp}, func(in *bufio.Reader) error {
		first, err := nextLine(in)
		if err != nil {
			return err
		}
		fmt.Fprintf(c.stderr, "The backup has %s\n", mebibytes(first.Size))
		if first.Unsealed > 0 {
			fmt.Fprintf(c.stderr, "The last edits in the backup have no checksum, because the agent could not write it within %s. Edits: %d. After a restore, nobody can tell whether these rows are damaged. To get a backup with every checksum, try again when no program writes\n", reads.SealFor, first.Unsealed)
		}
		sum := sha256.New()
		progress := &progress{to: c.stderr, size: first.Size, said: time.Now()}
		from := io.LimitReader(in, first.Size)
		if _, err := io.Copy(io.MultiWriter(to, sum, progress), from); err != nil {
			return fmt.Errorf("writing the backup: %w", err)
		}
		last, err := nextLine(in)
		if err != nil {
			return err
		}
		if last.End == nil || last.End.SHA256 != hex.EncodeToString(sum.Sum(nil)) {
			return errors.New("the checksum of the backup is wrong, so try again")
		}
		return nil
	})
}

// progress says every few seconds how much arrived.
type progress struct {
	to         io.Writer
	size, done int64
	said       time.Time
}

const progressEvery = 5 * time.Second

func (p *progress) Write(b []byte) (int, error) {
	p.done += int64(len(b))
	if time.Since(p.said) >= progressEvery && p.done < p.size {
		p.said = time.Now()
		fmt.Fprintf(p.to, "Read %s of %s\n", mebibytes(p.done), mebibytes(p.size))
	}
	return len(b), nil
}

func mebibytes(n int64) string { return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20)) }

func isTerminal(stream any) bool {
	f, ok := stream.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}
