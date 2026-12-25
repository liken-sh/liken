package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRecorded(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	r := Recorded{Dir: t.TempDir(), Name: "one", BootID: testBoot}
	read := func(r Recorded, want int64) {
		t.Helper()
		if got, err := r.Read(); got != want || err != nil {
			t.Errorf("%+v: got %d and the error %v, want %d", r, got, err, want)
		}
	}
	read(r, 0)
	for _, counter := range []int64{41, 42} {
		if err := r.Write(counter); err != nil {
			t.Fatal(err)
		}
		read(r, counter)
	}
	read(Recorded{Dir: r.Dir, Name: "two", BootID: testBoot}, 0)
	read(Recorded{Dir: r.Dir, Name: "one", BootID: "boot-2"}, 0)
	if err := (Recorded{Dir: filepath.Join(r.Dir, "gone"), Name: "one"}).Write(1); err == nil {
		t.Error("a counter was written into a directory that does not exist")
	}
	if err := os.WriteFile(r.path(), []byte(testBoot+" many"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Read(); err == nil {
		t.Error("a broken file gave no error")
	}
}
