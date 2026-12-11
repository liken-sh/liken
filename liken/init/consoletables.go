package main

// A leader prints the node table and then the pod table on the console
// as k3s brings the node up. The console is the only place that shows
// a boot before the operator's pod runs, on a machine with no shell.
//
// k3s does not depend on this report, so by the rule in components.go
// it would run in the cluster. It runs on the machine plane because
// the console is the only place that shows the boot before the
// operator's pod runs. It starts when k3s sends READY=1
// (k3ssupervisor.go).
//
// The report reads each table through `k3s kubectl get --watch`.
// kubectl prints one line for each object that changes, and not the
// whole table, so the report records the status of each object to
// decide when the table is done. kubectl can write a long first list
// in more than one write, and the report cannot tell where that list
// ends. So when the table looks done, the report confirms it with a
// one-shot `k3s kubectl get`, whose output ends when kubectl exits.

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const (
	// consoleTableTimeout is how long the report watches each table.
	consoleTableTimeout = 5 * time.Minute
	// kubectlRetryWait is the wait before kubectl runs again after it
	// exits. k3s can send READY=1 before it has written the admin
	// kubeconfig, and kubectl exits at once until the file exists. No
	// event tells init when k3s writes it.
	kubectlRetryWait = time.Second
)

// reportWhenReady prints the node table until a node is Ready, and then
// the pod table until every pod is Running or Completed, each for at
// most consoleTableTimeout. It returns nil in every case, and has an
// error result only to match machinePlane.start.
func reportWhenReady(ctx context.Context) error {
	nodes := &watchedTable{nameColumns: 1}
	if reportTable(ctx, "node", kubectlWatch("nodes"), kubectlList("nodes"), nodes, (*watchedTable).anyReady) {
		fmt.Println("liken: the node is Ready")
	} else {
		if ctx.Err() == nil {
			fmt.Println("liken: the node was not Ready after 5 minutes, and k3s may still make it Ready")
		}
		return nil
	}
	pods := &watchedTable{nameColumns: 2}
	if reportTable(ctx, "pod", kubectlWatch("pods", "-A"), kubectlList("pods", "-A"), pods, (*watchedTable).allRunningOrCompleted) {
		fmt.Println("liken: all pods are Running or Completed")
	} else if ctx.Err() == nil {
		fmt.Println("liken: not all pods were Running or Completed after 5 minutes, see the pod status lines above")
	}
	return nil
}

// watchedTable is the state of each object of a kubectl watch, by
// name. With --output-watch-events, each line starts with the event
// (ADDED, MODIFIED, DELETED), then the columns that name the object,
// then the status column.
type watchedTable struct {
	// nameColumns is how many columns name an object: the name, or the
	// namespace and the name.
	nameColumns int
	status      map[string]string
}

// apply records the object of one line of the watch.
func (t *watchedTable) apply(line string) {
	fields := strings.Fields(line)
	if len(fields) < t.nameColumns+2 {
		return
	}
	if t.status == nil {
		t.status = map[string]string{}
	}
	name := strings.Join(fields[1:1+t.nameColumns], "/")
	if fields[0] == "DELETED" {
		delete(t.status, name)
		return
	}
	// The pod table has a READY column, such as 1/1, before its status.
	column := 1 + t.nameColumns
	if t.nameColumns == 2 {
		column++
	}
	if column < len(fields) {
		t.status[name] = fields[column]
	}
}

// anyReady reports whether a node's status is exactly Ready, so
// NotReady does not match.
func (t *watchedTable) anyReady() bool {
	for _, status := range t.status {
		if status == "Ready" {
			return true
		}
	}
	return false
}

// allRunningOrCompleted reports whether the table has pods, and every
// one of them is Running or Completed.
func (t *watchedTable) allRunningOrCompleted() bool {
	for _, status := range t.status {
		if status != "Running" && status != "Completed" {
			return false
		}
	}
	return len(t.status) > 0
}

// reportTable prints each line of a watch with prefix, until settled
// returns true, consoleTableTimeout passes, or ctx ends. It returns
// whether settled returned true. When the watch ends, it opens the
// watch again after kubectlRetryWait, unless a reboot has begun. The
// reboot path ends every process, kubectl included, before it stops
// the machine plane, and a kubectl started after that would run while
// the reboot waits for this report to return.
func reportTable(ctx context.Context, prefix string, open, list func() (io.ReadCloser, error),
	table *watchedTable, settled func(*watchedTable) bool) bool {
	ctx, cancel := context.WithTimeout(ctx, consoleTableTimeout)
	defer cancel()
	for {
		if shuttingDown.Load() {
			return false
		}
		if stream, err := open(); err == nil {
			if readTable(ctx, prefix, stream, list, table, settled) {
				return true
			}
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(kubectlRetryWait):
		}
	}
}

// readTable reads one watch until the table is settled, the watch
// ends, or ctx ends. It checks settled when it has read every byte
// that kubectl wrote so far. The table can then still lack part of
// kubectl's first list, so a table that looks settled counts only
// when a one-shot list confirms it (listSettled). When the list does
// not confirm it, an object is about to change or appear, and its
// watch event starts the next check.
func readTable(ctx context.Context, prefix string, stream io.ReadCloser, list func() (io.ReadCloser, error),
	table *watchedTable, settled func(*watchedTable) bool) bool {
	stop := context.AfterFunc(ctx, func() { stream.Close() })
	defer stop()
	defer stream.Close()
	r := bufio.NewReaderSize(stream, 64*1024)
	for {
		line, err := r.ReadString('\n')
		if line = strings.TrimRight(line, "\r\n"); line != "" {
			fmt.Printf("liken: %s: %s\n", prefix, line)
			table.apply(line)
		}
		if err != nil {
			return false
		}
		if r.Buffered() == 0 && settled(table) && !shuttingDown.Load() &&
			listSettled(list, table.nameColumns, settled) {
			return true
		}
	}
}

// listSettled reads the whole output of a one-shot kubectl get into a
// new table, and reports whether that table is settled. The output has
// no event column, so each line is recorded as ADDED. A list that
// kubectl cannot write counts as not settled.
func listSettled(list func() (io.ReadCloser, error), nameColumns int, settled func(*watchedTable) bool) bool {
	stream, err := list()
	if err != nil {
		return false
	}
	defer stream.Close()
	listed := &watchedTable{nameColumns: nameColumns}
	r := bufio.NewReader(stream)
	for {
		line, err := r.ReadString('\n')
		if line = strings.TrimSpace(line); line != "" {
			listed.apply("ADDED " + line)
		}
		if err == io.EOF {
			return settled(listed)
		}
		if err != nil {
			return false
		}
	}
}

// kubectlList returns the function that starts a one-shot
// `k3s kubectl get <args>`.
func kubectlList(args ...string) func() (io.ReadCloser, error) {
	return func() (io.ReadCloser, error) {
		full := append([]string{"kubectl", "get"}, args...)
		full = append(full, "--no-headers")
		return startKubectl(full...)
	}
}

// kubectlWatch returns the function that starts
// `k3s kubectl get <args> --watch`.
func kubectlWatch(args ...string) func() (io.ReadCloser, error) {
	return func() (io.ReadCloser, error) {
		full := append([]string{"kubectl", "get"}, args...)
		full = append(full, "--watch", "--output-watch-events", "--no-headers")
		return startKubectl(full...)
	}
}

// kubectlStream is the output of a kubectl that startKubectl started.
// Close kills kubectl through its process handle, for the reason that
// k3sProcess.signal gives. Close does not wait for the reaper's status,
// because the reboot path stops the reaper and then waits for this
// report to return. A goroutine waits for the status and then releases
// the handle. Close does this only once, because the reaper reports
// each pid once, and a second deaths.await would block forever.
type kubectlStream struct {
	io.ReadCloser
	process interface {
		Kill() error
		Release() error
	}
	pid   int
	close sync.Once
}

func (k *kubectlStream) Close() error {
	k.close.Do(func() {
		_ = k.process.Kill()
		_ = k.ReadCloser.Close()
		go func() {
			deaths.await(k.pid)
			_ = k.process.Release()
		}()
	})
	return nil
}

func startKubectl(args ...string) (io.ReadCloser, error) {
	cmd := exec.Command(k3sBinary, args...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = nil
	if err := deaths.start(cmd); err != nil {
		return nil, err
	}
	return &kubectlStream{ReadCloser: out, process: cmd.Process, pid: cmd.Process.Pid}, nil
}
