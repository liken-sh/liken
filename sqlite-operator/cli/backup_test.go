package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ncruces/go-sqlite3"
	"golang.org/x/sys/unix"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/client-go/kubernetes/fake"
)

func position(t *testing.T, name string) string {
	t.Helper()
	c, err := sqlite3.OpenFlags(name, sqlite3.OPEN_READONLY)
	check(t, err)
	defer c.Close()
	stmt, _, err := c.Prepare("SELECT position FROM plays")
	check(t, err)
	defer stmt.Close()
	stmt.Step()
	check(t, stmt.Err())
	return stmt.ColumnText(0)
}

func onlyFile(t *testing.T, dir, name string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	check(t, err)
	if len(entries) != 1 || entries[0].Name() != name {
		t.Errorf("the directory has %v, want only %s", entries, name)
	}
}

func TestBackup(t *testing.T) {
	w := newWorld(t)
	dir, _ := w.copy(`INSERT INTO plays VALUES ('film-1', 7)`)
	w.keeper("node-1", true, dir)
	name := filepath.Join(t.TempDir(), "progress.sqlite")
	check(t, os.WriteFile(name, []byte("the backup of yesterday"), 0o600))

	out, said, err := w.run("", "backup", "progress", "-f", name)
	check(t, err)
	if out != "" || !strings.Contains(said, "The backup has 0.") || !strings.Contains(said, "from the copy of the node node-1") {
		t.Errorf("the plugin printed %q, and said %q", out, said)
	}
	if got := position(t, name); got != "7" {
		t.Errorf("the position is %q", got)
	}
	onlyFile(t, filepath.Dir(name), "progress.sqlite")

	out, _, err = w.run("", "backup", "progress")
	check(t, err)
	raw, err := os.ReadFile(name)
	check(t, err)
	if out != string(raw) {
		t.Errorf("the standard output has %d bytes, and they are not those of the file with %d", len(out), len(raw))
	}

	_, _, err = w.run("", "backup", "progress", "-f", filepath.Dir(name))
	failsWith(t, err, "is a directory")
}

// TestABackupWithoutEachChecksum has an agent that cannot seal the last edit.
func TestABackupWithoutEachChecksum(t *testing.T) {
	w := newWorld(t)
	dir, c := w.copy(`INSERT INTO plays VALUES ('film-1', 7)`)
	check(t, c.Exec(`UPDATE liken_state SET sealed_through = seq - 1`))
	w.keeper("node-1", true, dir)
	name := filepath.Join(t.TempDir(), "progress.sqlite")
	_, said, err := w.run("", "backup", "progress", "-f", name)
	check(t, err)
	if !strings.Contains(said, "no checksum") || !strings.Contains(said, "Edits: 1") {
		t.Errorf("the plugin said %q", said)
	}
	if got := position(t, name); got != "7" {
		t.Errorf("the position is %q", got)
	}
}

// TestTheCheckWithoutAPlaceForTemporaryFiles has a container without /tmp.
func TestTheCheckWithoutAPlaceForTemporaryFiles(t *testing.T) {
	name := filepath.Join(t.TempDir(), "backup.sqlite")
	c, err := sqlite3.Open(name)
	check(t, err)
	check(t, c.Exec(`CREATE TABLE plays(id TEXT NOT NULL PRIMARY KEY, position INTEGER NOT NULL);
		CREATE INDEX by_position ON plays(position, id);
		WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n LIMIT 60000) INSERT INTO plays SELECT i || hex(randomblob(150)), i FROM n`))
	check(t, c.Close())
	t.Setenv("SQLITE_TMPDIR", filepath.Join(t.TempDir(), "missing"))
	check(t, integrity(name))
}

// TestABackupThatFails keeps the old file, and leaves nothing else.
func TestABackupThatFails(t *testing.T) {
	const cut = "ended before it was complete"
	for _, tc := range []struct {
		name string
		// change gets the answer of the pod.
		change func(answer string) (string, error)
		want   string
	}{
		{"nothing comes", func(string) (string, error) { return "", nil }, cut},
		{"cut after a quarter", func(a string) (string, error) { return a[:len(a)/4], nil }, cut},
		{"cut in the middle", func(a string) (string, error) { return a[:len(a)/2], nil }, cut},
		{"cut after three quarters", func(a string) (string, error) { return a[:len(a)*3/4], nil }, cut},
		{"cut before the end", func(a string) (string, error) { return a[:strings.LastIndex(a, `{"end"`)], nil }, cut},
		{"cut in the last line", func(a string) (string, error) { return a[:len(a)-2], nil }, cut},
		{"cut with an error", func(a string) (string, error) { return a[:len(a)/2], errors.New("connection reset") }, "connection reset"},
		{"another byte", func(a string) (string, error) { return a[:len(a)/2] + "#" + a[len(a)/2+1:], nil }, "checksum"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			dir, _ := w.copy(`INSERT INTO plays VALUES ('film-1', 7)`)
			w.keeper("node-1", true, dir)
			w.exec = func(ctx context.Context, at place, stdin io.Reader, stdout, stderr io.Writer) error {
				var all strings.Builder
				real := world{dirs: w.dirs, agent: w.agent}
				if err := real.inPod(ctx, at, stdin, &all, stderr); err != nil {
					return err
				}
				answer, err := tc.change(all.String())
				io.WriteString(stdout, answer)
				return err
			}
			name := filepath.Join(t.TempDir(), "progress.sqlite")
			check(t, os.WriteFile(name, []byte("the backup of yesterday"), 0o600))
			_, _, err := w.run("", "backup", "progress", "-f", name)
			failsWith(t, err, tc.want)
			onlyFile(t, filepath.Dir(name), "progress.sqlite")
			old, err := os.ReadFile(name)
			check(t, err)
			if string(old) != "the backup of yesterday" {
				t.Errorf("the file has %d other bytes", len(old))
			}
			_, _, err = w.run("", "backup", "progress")
			failsWith(t, err, "not a complete backup", tc.want)
		})
	}
}

// TestABackupOfADamagedCopy has a page that no reader looked at before.
func TestABackupOfADamagedCopy(t *testing.T) {
	w := newWorld(t)
	dir, c := w.copy(`WITH RECURSIVE i(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM i LIMIT 5000) INSERT INTO plays SELECT 'film-' || i, i FROM i`)
	_, _, err := c.WALCheckpoint("main", sqlite3.CHECKPOINT_TRUNCATE)
	check(t, err)
	file, err := os.OpenFile(filepath.Join(dir, "database.sqlite"), os.O_RDWR, 0)
	check(t, err)
	info, err := file.Stat()
	check(t, err)
	_, err = file.WriteAt([]byte(strings.Repeat("\xff", 4096)), info.Size()-4096)
	check(t, errors.Join(err, file.Close()))
	w.keeper("node-1", true, dir)
	name := filepath.Join(t.TempDir(), "progress.sqlite")
	_, _, err = w.run("", "backup", "progress", "-f", name)
	failsWith(t, err, "is damaged", "was not written")
	if left, err := os.ReadDir(filepath.Dir(name)); err != nil || len(left) != 0 {
		t.Errorf("the directory has %v, %v", left, err)
	}
}

func TestADiskThatIsFull(t *testing.T) {
	w := newWorld(t)
	dir, _ := w.copy("")
	w.keeper("node-1", true, dir)
	p := place{Node: "node-1", Pod: "keeper-node-1"}
	c := &cluster{exec: w.inPod, stderr: io.Discard}
	err := c.backup(t.Context(), p, false, full{})
	failsWith(t, err, "writing the backup: no space left")
}

// TestABackupThatCannotHaveItsName ends before the pod reads anything.
func TestABackupThatCannotHaveItsName(t *testing.T) {
	w := newWorld(t)
	dir, _ := w.copy("")
	w.keeper("node-1", true, dir)
	_, _, err := w.run("", "backup", "progress", "-f", filepath.Join(t.TempDir(), "missing", "progress.sqlite"))
	failsWith(t, err, "no such file or directory")
	if started := w.readFrom(); len(started) != 0 {
		t.Errorf("the plugin read %v", started)
	}
}

// terminal gives the side of a person and the side of the plugin.
func terminal(t *testing.T) (person, plugin *os.File) {
	t.Helper()
	person, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	check(t, err)
	t.Cleanup(func() { person.Close() })
	check(t, unix.IoctlSetPointerInt(int(person.Fd()), unix.TIOCSPTLCK, 0))
	number, err := unix.IoctlGetInt(int(person.Fd()), unix.TIOCGPTN)
	check(t, err)
	plugin, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|unix.O_NOCTTY, 0)
	check(t, err)
	t.Cleanup(func() { plugin.Close() })
	return person, plugin
}

func TestABackupToATerminal(t *testing.T) {
	_, screen := terminal(t)
	err := plugin{stdout: screen, stderr: io.Discard, connect: func(genericclioptions.RESTClientGetter) (*cluster, error) {
		return &cluster{clientset: fake.NewClientset()}, nil
	}}.run(t.Context(), []string{"backup", "progress"})
	failsWith(t, err, "name it with -f")
}

func TestTheProgressOfABackup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var said strings.Builder
		p := &progress{to: &said, size: 4 << 20, said: time.Now()}
		for range 4 {
			time.Sleep(progressEvery - time.Second)
			p.Write(make([]byte, 1<<20))
		}
		if want := "Read 2.0 MiB of 4.0 MiB\n"; said.String() != want {
			t.Errorf("it says %q, want %q", said.String(), want)
		}
	})
}

type full struct{}

func (full) Write([]byte) (int, error) { return 0, errors.New("no space left on device") }
