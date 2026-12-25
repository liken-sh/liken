package main

import (
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"
)

// gaps prints, for each of the nodes, the longest time without a commit
// between two times in seconds since the Unix epoch. It fails when SQLite
// refused a write in that time, or when a node committed nothing.
func gaps(out io.Writer, path, from, until string, nodes []string) error {
	log, err := readAccount(path)
	if err != nil {
		return err
	}
	var bounds [2]time.Time
	for i, text := range []string{from, until} {
		seconds, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			return err
		}
		bounds[i] = time.Unix(seconds, 0)
	}
	var problems []error
	for _, node := range nodes {
		last, longest, commits, refused := bounds[0], time.Duration(0), 0, 0
		for _, e := range log {
			if e.Node != node || e.Received.Before(bounds[0]) || e.Received.After(bounds[1]) {
				continue
			}
			switch e.Kind {
			case "commit":
				commits++
				longest = max(longest, e.Received.Sub(last))
				last = e.Received
			case "refused", "full":
				refused++
			}
		}
		longest = max(longest, bounds[1].Sub(last))
		fmt.Fprintf(out, "%s\t%.3f\t%d\t%d\n", node, longest.Seconds(), commits, refused)
		if refused > 0 || commits == 0 {
			problems = append(problems, fmt.Errorf("%s made %d commits, and SQLite refused %d writes", node, commits, refused))
		}
	}
	return errors.Join(problems...)
}
