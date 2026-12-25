package pod

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/sqlite-operator/reads"
)

// TestAFileThatIsSwapped has root in a container, which puts the file of its copy
// and a link to another copy in each other's place all the time.
func TestAFileThatIsSwapped(t *testing.T) {
	for name, r := range map[string]reads.Request{"a query": {Query: "SELECT v FROM t"}, "a backup": {Backup: true}} {
		for _, suffix := range []string{"", "-wal", "-shm"} {
			t.Run(name+" database.sqlite"+suffix, func(t *testing.T) {
				root := t.TempDir()
				mine, theirs := filepath.Join(root, "mine"), filepath.Join(root, "theirs")
				for dir, text := range map[string]string{mine: "of mine", theirs: "a secret"} {
					unused(t, aCopy(t, dir, `CREATE TABLE t(v); INSERT INTO t VALUES ('`+text+`')`))
				}
				link, file := filepath.Join(mine, "link"), filepath.Join(mine, "database.sqlite"+suffix)
				check(t, os.Symlink("../theirs/database.sqlite"+suffix, link))
				stop, stopped := make(chan struct{}), make(chan struct{})
				go func() {
					defer close(stopped)
					for {
						select {
						case <-stop:
							return
						default:
							unix.Renameat2(unix.AT_FDCWD, link, unix.AT_FDCWD, file, unix.RENAME_EXCHANGE)
						}
					}
				}()
				request, err := json.Marshal(r)
				check(t, err)
				through, others := 0, 0
				for range 100 {
					in, open := io.Pipe()
					go open.Write(append(request, '\n'))
					var out bytes.Buffer
					if err := (Places{Keeper: mine}).Serve(context.Background(), in, &out); err == nil {
						through++
					}
					open.Close()
					if bytes.Contains(out.Bytes(), []byte("a secret")) {
						others++
					}
				}
				close(stop)
				<-stopped
				if others > 0 {
					t.Errorf("%d of 100 read the other copy", others)
				}
				t.Logf("%d of 100 read the copy", through)
			})
		}
	}
}
