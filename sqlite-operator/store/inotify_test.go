package store

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// instances counts the inotify instances of this process.
func instances(t *testing.T) (n int) {
	t.Helper()
	open, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range open {
		// The descriptor of this listing is gone already.
		if to, err := os.Readlink("/proc/self/fd/" + f.Name()); err == nil && to == "anon_inode:inotify" {
			n++
		}
	}
	return n
}

func logIn(t *testing.T, dir string) string {
	t.Helper()
	log := filepath.Join(dir, FileName+"-wal")
	if err := os.WriteFile(log, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return log
}

func write(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func heard(t *testing.T, w *logWatch, what string) logEvent {
	t.Helper()
	select {
	case e, ok := <-w.events:
		if ok {
			return e
		}
		t.Fatalf("the watch ended before %s", what)
	case <-time.After(20 * time.Second):
		t.Fatalf("no event for %s", what)
	}
	return logEvent{}
}

func watchLog(t *testing.T, log string) *logWatch {
	t.Helper()
	w, err := newLogWatch(log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.close)
	return w
}

// The kernel often gives a user 128 instances, and the kubelet needs some.
func TestAllCopiesShareOneInotifyInstance(t *testing.T) {
	before := instances(t)
	var logs []string
	var watches []*logWatch
	for range 300 {
		logs = append(logs, logIn(t, t.TempDir()))
		watches = append(watches, watchLog(t, logs[len(logs)-1]))
	}
	if n := instances(t) - before; n != 1 {
		t.Errorf("300 copies have %d instances, want 1", n)
	}
	write(t, logs[299])
	heard(t, watches[299], "a write to the last log")
	select {
	case e := <-watches[0].events:
		t.Errorf("the first copy heard of a write to the last one: %+v", e)
	default:
	}
	for _, w := range watches {
		w.close()
	}
	if n := instances(t) - before; n != 0 {
		t.Errorf("%d instances are left", n)
	}
	again := watchLog(t, logs[0])
	write(t, logs[0])
	heard(t, again, "a write after the instance was gone")
}

// The kernel gives two watches of one file the same number.
func TestTwoWatchesOfOneLog(t *testing.T) {
	t.Parallel()
	log := logIn(t, t.TempDir())
	first, second := watchLog(t, log), watchLog(t, log)
	write(t, log)
	heard(t, first, "a write")
	heard(t, second, "a write")
	first.close()
	write(t, log)
	heard(t, second, "a write after the first watch ended")
}

// A watch that began before the error is still there when the first copy opens
// again.
func TestAnErrorOfTheInstanceEndsItForAllCopies(t *testing.T) {
	log := logIn(t, t.TempDir())
	first := watchLog(t, log)
	if err := shared.file.SetReadDeadline(time.Now()); err != nil {
		t.Fatal(err)
	}
	if e := heard(t, first, "the error"); !e.lost || !e.gone {
		t.Errorf("got %+v for the error", e)
	}
	second := watchLog(t, log)
	write(t, log)
	heard(t, second, "a write to a log with a new instance")
	first.close()
	write(t, log)
	heard(t, second, "a write after the first watch ended")
}

func TestANewLogIsWatched(t *testing.T) {
	dir := t.TempDir()
	log := logIn(t, dir)
	w := watchLog(t, log)
	if err := os.Rename(log, filepath.Join(dir, "old")); err != nil {
		t.Fatal(err)
	}
	for !heard(t, w, "the moved log").gone {
	}
	logIn(t, dir)
	for !heard(t, w, "the new log").gone {
	}
	// The events of the new name can still come.
	time.Sleep(50 * time.Millisecond)
	select {
	case <-w.events:
	default:
	}
	write(t, log)
	if e := heard(t, w, "a write to the new log"); e.gone {
		t.Errorf("got %+v for a write to the new log", e)
	}
}

func TestDispatch(t *testing.T) {
	t.Parallel()
	record := func(watch int32, mask uint32, name string) []byte {
		b := binary.NativeEndian.AppendUint32(nil, uint32(watch))
		b = binary.NativeEndian.AppendUint32(b, mask)
		b = binary.NativeEndian.AppendUint32(b, 0)
		b = binary.NativeEndian.AppendUint32(b, uint32(len(name)))
		return append(b, name...)
	}
	const dir, log, otherDir, otherLog = 1, 2, 3, 4
	for _, c := range []struct {
		name        string
		events      []byte
		want, other *logEvent
	}{
		{"a write", record(log, unix.IN_MODIFY, ""), &logEvent{}, nil},
		{"an overflow", record(-1, unix.IN_Q_OVERFLOW, ""), &logEvent{lost: true}, &logEvent{lost: true}},
		{"a write and an overflow", append(record(log, unix.IN_MODIFY, ""), record(-1, unix.IN_Q_OVERFLOW, "")...), &logEvent{lost: true}, &logEvent{lost: true}},
		{"the log deleted", record(log, unix.IN_DELETE_SELF, ""), &logEvent{gone: true}, nil},
		{"the log's name deleted", record(dir, unix.IN_DELETE, "x-wal\x00\x00\x00"), &logEvent{gone: true}, nil},
		{"the same name in another directory", record(otherDir, unix.IN_DELETE, "x-wal\x00\x00\x00"), nil, &logEvent{gone: true}},
		{"another file", record(dir, unix.IN_CREATE, "reserve\x00"), nil, nil},
		{"the end of a watch", record(log, unix.IN_IGNORED, ""), nil, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			one := &logWatch{path: "/one/x-wal", dir: dir, log: log, events: make(chan logEvent, 1)}
			two := &logWatch{path: "/two/x-wal", dir: otherDir, log: otherLog, events: make(chan logEvent, 1)}
			n := &inotify{users: map[int32]map[*logWatch]bool{dir: {one: true}, log: {one: true}, otherDir: {two: true}, otherLog: {two: true}}}
			n.dispatch(c.events)
			for w, want := range map[*logWatch]*logEvent{one: c.want, two: c.other} {
				var got *logEvent
				select {
				case e := <-w.events:
					got = &e
				default:
				}
				if (got == nil) != (want == nil) || got != nil && *got != *want {
					t.Errorf("%s got %+v, want %+v", w.path, got, want)
				}
			}
		})
	}
}
