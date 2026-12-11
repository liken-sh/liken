package main

import (
	"errors"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// fakeWatch is a kubectl watch that the test writes to. Each write is
// one read that the report gets from the pipe. listed is the output of
// a one-shot kubectl get at that moment, which the report reads to
// confirm a table that looks settled.
type fakeWatch struct {
	opens  int
	fails  int
	listed string
	reader *io.PipeReader
	writer *io.PipeWriter
}

// list returns the output of a one-shot kubectl get.
func (w *fakeWatch) list() (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader(w.listed)), nil
}

// open fails the first fails times, as kubectl does before k3s writes
// the admin kubeconfig, and then returns a new stream.
func (w *fakeWatch) open() (io.ReadCloser, error) {
	w.opens++
	if w.opens <= w.fails {
		return nil, errors.New("the admin kubeconfig does not exist yet")
	}
	w.reader, w.writer = io.Pipe()
	return w.reader, nil
}

func (w *fakeWatch) write(t *testing.T, lines string) {
	t.Helper()
	if _, err := w.writer.Write([]byte(lines)); err != nil {
		t.Fatalf("writing to the watch: %v", err)
	}
	synctest.Wait()
}

// startReport runs reportTable over w and returns the channel of its
// result.
func startReport(t *testing.T, w *fakeWatch, table *watchedTable, settled func(*watchedTable) bool) chan bool {
	t.Helper()
	result := make(chan bool, 1)
	go func() { result <- reportTable(t.Context(), "pod", w.open, w.list, table, settled) }()
	synctest.Wait()
	return result
}

func TestThePodTableSettlesWhenEveryPodRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := &fakeWatch{}
		pods := &watchedTable{nameColumns: 2}
		result := startReport(t, w, pods, (*watchedTable).allRunningOrCompleted)

		w.write(t, "ADDED   kube-system   coredns-abc   1/1   Running   0   1m\n"+
			"ADDED   kube-system   helm-install-xyz   0/1   Completed   0   1m\n"+
			"ADDED   kube-system   metrics-def   0/1   Pending   0   2s\n")
		if len(result) != 0 {
			t.Fatal("the report returned with a Pending pod, want it to keep watching")
		}
		w.listed = "kube-system   coredns-abc   1/1   Running   0   1m\n" +
			"kube-system   helm-install-xyz   0/1   Completed   0   1m\n" +
			"kube-system   metrics-def   1/1   Running   0   9s\n"
		w.write(t, "MODIFIED   kube-system   metrics-def   1/1   Running   0   9s\n")

		if len(result) != 1 || !<-result {
			t.Error("the report did not settle when every pod was Running or Completed, want it settled")
		}
	})
}

// kubectl can write a long first list in more than one write, and the
// report can read the first part before kubectl writes the rest. A
// table built from that part can look settled while a pod in the rest
// is Pending, so the report confirms the table with a one-shot list.
func TestThePodTableDoesNotSettleOnPartOfTheFirstList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := &fakeWatch{}
		pods := &watchedTable{nameColumns: 2}
		result := startReport(t, w, pods, (*watchedTable).allRunningOrCompleted)

		w.listed = "kube-system   coredns-abc   1/1   Running   0   1m\n" +
			"kube-system   metrics-def   0/1   Pending   0   2s\n"
		w.write(t, "ADDED   kube-system   coredns-abc   1/1   Running   0   1m\n")
		if len(result) != 0 {
			t.Fatal("the report settled on the first part of the list while metrics-def is Pending, want it to keep watching")
		}
		w.write(t, "ADDED   kube-system   metrics-def   0/1   Pending   0   2s\n")
		w.listed = "kube-system   coredns-abc   1/1   Running   0   1m\n" +
			"kube-system   metrics-def   1/1   Running   0   9s\n"
		w.write(t, "MODIFIED   kube-system   metrics-def   1/1   Running   0   9s\n")

		if len(result) != 1 || !<-result {
			t.Error("the report did not settle when every pod was Running, want it settled")
		}
	})
}

func TestADeletedPodLeavesTheTable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := &fakeWatch{}
		pods := &watchedTable{nameColumns: 2}
		result := startReport(t, w, pods, (*watchedTable).allRunningOrCompleted)

		w.write(t, "ADDED   kube-system   coredns-abc   1/1   Running   0   1m\n"+
			"ADDED   kube-system   old-pod   0/1   Terminating   0   1m\n")
		w.listed = "kube-system   coredns-abc   1/1   Running   0   1m\n"
		w.write(t, "DELETED   kube-system   old-pod   0/1   Terminating   0   1m\n")

		if len(result) != 1 || !<-result {
			t.Error("the report did not settle after the only pod that was not Running was deleted, want it settled")
		}
	})
}

func TestTheNodeTableSettlesOnReadyAndNotOnNotReady(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := &fakeWatch{}
		nodes := &watchedTable{nameColumns: 1}
		result := startReport(t, w, nodes, (*watchedTable).anyReady)

		w.write(t, "ADDED   node-1   NotReady   control-plane   1s   v1.33\n")
		if len(result) != 0 {
			t.Fatal("the report returned for a NotReady node, want it to keep watching")
		}
		w.listed = "node-1   Ready   control-plane   9s   v1.33\n"
		w.write(t, "MODIFIED   node-1   Ready   control-plane   9s   v1.33\n")

		if len(result) != 1 || !<-result {
			t.Error("the report did not settle when the node was Ready, want it settled")
		}
	})
}

func TestTheReportRunsKubectlAgainUntilTheKubeconfigExists(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := &fakeWatch{fails: 3}
		nodes := &watchedTable{nameColumns: 1}
		result := startReport(t, w, nodes, (*watchedTable).anyReady)

		time.Sleep(3 * kubectlRetryWait)
		synctest.Wait()
		w.listed = "node-1   Ready   control-plane   9s   v1.33\n"
		w.write(t, "ADDED   node-1   Ready   control-plane   9s   v1.33\n")

		if len(result) != 1 || !<-result {
			t.Errorf("the report did not settle after kubectl ran %d times, want it settled on the fourth", w.opens)
		}
	})
}

func TestTheReportGivesUpAtItsDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := &fakeWatch{}
		nodes := &watchedTable{nameColumns: 1}
		result := startReport(t, w, nodes, (*watchedTable).anyReady)
		w.write(t, "ADDED   node-1   NotReady   control-plane   1s   v1.33\n")

		time.Sleep(consoleTableTimeout)
		synctest.Wait()

		if len(result) != 1 || <-result {
			t.Error("the report did not return false at its deadline for a node that is never Ready, want false")
		}
	})
}

// The reboot path ends every process, kubectl included, before it
// stops the machine plane, so a kubectl started after that would run
// while the reboot waits for the report to return.
func TestTheReportStartsNoKubectlOnceTheRebootBegins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := &fakeWatch{}
		nodes := &watchedTable{nameColumns: 1}
		result := startReport(t, w, nodes, (*watchedTable).anyReady)

		shuttingDown.Store(true)
		t.Cleanup(func() { shuttingDown.Store(false) })
		w.writer.Close()
		time.Sleep(time.Minute)
		synctest.Wait()

		if w.opens != 1 {
			t.Errorf("kubectl started %d times, want once, because the reboot began before the watch ended", w.opens)
		}
		if len(result) != 1 || <-result {
			t.Error("the report did not return unsettled after the reboot began, want it to return")
		}
	})
}

// fakeKubectl is a kubectl process whose death the reaper has not
// reported, as after the reboot path stops the reaper.
type fakeKubectl struct{ pid int }

func (fakeKubectl) Kill() error    { return nil }
func (fakeKubectl) Release() error { return nil }

func TestClosingAWatchDoesNotWaitForTheReaper(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const pid = 1 << 22
		deaths.expect(pid)
		reader, _ := io.Pipe()
		stream := &kubectlStream{ReadCloser: reader, process: fakeKubectl{pid}, pid: pid}
		closed := make(chan struct{})
		go func() {
			stream.Close()
			close(closed)
		}()
		synctest.Wait()

		select {
		case <-closed:
		default:
			t.Error("Close waits for the reaper to report kubectl's death, want it to return, because the reaper can have stopped")
		}
		deaths.record(pid, 0)
		synctest.Wait()
	})
}
