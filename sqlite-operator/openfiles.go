package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/ncruces/go-sqlite3"
	"golang.org/x/sys/unix"
)

// lacksDescriptors reports whether the process or the node has too many open files. This
// says nothing about the file of a copy or its disk, and it ends without a repair.
func lacksDescriptors(err error) bool {
	return errors.Is(err, unix.EMFILE) || errors.Is(err, unix.ENFILE)
}

// filesOfOpen is more than an open copy needs, which is 9 files and a socket.
const filesOfOpen = 16

// causeOfOpen adds that cause when SQLite only says that it cannot open a file. By then
// SQLite has closed what it had opened, so one free descriptor proves nothing.
func causeOfOpen(err error) error {
	if !errors.Is(err, sqlite3.CANTOPEN) || lacksDescriptors(err) {
		return err
	}
	for range filesOfOpen {
		file, cause := os.Open(os.DevNull)
		if lacksDescriptors(cause) {
			return fmt.Errorf("%w: %w", err, cause)
		}
		if cause == nil {
			defer file.Close()
		}
	}
	return err
}
