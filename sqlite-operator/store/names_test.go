package store

import "testing"

func TestAPercentSignInAName(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	dir := t.TempDir()
	s := openStore(t, dir, `CREATE TABLE "50%s %d" ("%v" TEXT NOT NULL PRIMARY KEY, "%" TEXT)`)
	must(t, program(t, dir), `INSERT INTO "50%s %d" VALUES ('one', 'x')`)
	if got := changes(t, s, 0); len(got) != 1 || len(got[0].Version.Columns) != 1 {
		t.Errorf("got %+v", got)
	}
}
