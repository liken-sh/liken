package storedump

import (
	"flag"
	"os"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "write the recorded files again")

// The tests of the Rust client make their databases from this file.
const recorded = "../../client/testdata/example.sql"

const schema = `CREATE TABLE plays (
  id TEXT NOT NULL PRIMARY KEY,
  position INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE TABLE play_people (
  play TEXT NOT NULL,
  person TEXT NOT NULL,
  PRIMARY KEY (play, person)
) STRICT;`

func TestTheRecordedCopyIsWhatTheStoreMakes(t *testing.T) {
	made, err := Of(t.Context(), schema)
	if err != nil {
		t.Fatal(err)
	}
	if *update {
		if err := os.WriteFile(recorded, []byte(made), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	held, err := os.ReadFile(recorded)
	if err != nil {
		t.Fatal(err)
	}
	if string(held) != made {
		t.Errorf("%s is not what the store makes now: run go test ./store/storedump -update", recorded)
	}
}

func TestASchemaThatTheStoreRefuses(t *testing.T) {
	if _, err := Of(t.Context(), "CREATE TABLE plays (id TEXT)"); err == nil || !strings.Contains(err.Error(), "plays") {
		t.Errorf("got the error %v, want the one of the store", err)
	}
}
