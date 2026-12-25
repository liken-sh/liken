package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync/atomic"
)

// These are the operations on the files of the agent. A test can let each of them
// fail, because every one is a place where the disk can end a repair. The files of
// SQLite have store.FailIO.

// failFile gives the error of an operation, and nil when it goes on.
var failFile atomic.Pointer[func(op, path, from string) error]

func planned(op, path string) error { return plannedMove(op, path, "") }

func plannedMove(op, path, from string) error {
	if fail := failFile.Load(); fail != nil {
		return (*fail)(op, path, from)
	}
	return nil
}

// replaceFile waits for the disk, so a power cut leaves the old file or the new
// one.
func replaceFile(name string, data []byte) error {
	if err := planned("write", name+".new"); err != nil {
		return err
	}
	file, err := os.OpenFile(name+".new", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err == nil {
		err = errors.Join(planned("sync", name+".new"), file.Sync())
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	if err := rename(name+".new", name); err != nil {
		return err
	}
	return syncDir(filepath.Dir(name))
}

func syncDir(dir string) error {
	if err := planned("sync", dir); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

func rename(from, to string) error {
	if err := plannedMove("rename", to, from); err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	return os.Rename(from, to)
}

func removeAll(name string) error {
	if err := planned("remove", name); err != nil {
		return err
	}
	return os.RemoveAll(name)
}

func readDir(dir string) ([]fs.DirEntry, error) {
	if err := planned("read", dir); err != nil {
		return nil, err
	}
	return os.ReadDir(dir)
}
