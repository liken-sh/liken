package main

// The copies in testdata/progress-copies are what the cr-sqlite extension of
// the Corrosion agent made of invented plays. The first copy lost its disk and
// filled again, the second heard nothing for a while, and only the third has
// the last play. united.sql is what the extension made of all three.

import (
	"bytes"
	"database/sql"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
)

// writeCopy makes a file with the tables of the progress store, and runs the
// changes in it.
func writeCopy(t *testing.T, changes ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	schema, err := os.ReadFile(progressSchemaPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range append([]string{string(schema)}, changes...) {
		if _, err := db.Exec(change); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func corrosionCopy(t *testing.T, name string, changes ...string) string {
	t.Helper()
	held, err := os.ReadFile(filepath.Join("testdata/progress-copies", name+".sql"))
	if err != nil {
		t.Fatal(err)
	}
	return writeCopy(t, append([]string{string(held)}, changes...)...)
}

// compareCopies answers the exit code and what the command printed.
func compareCopies(t *testing.T, arguments ...string) (int, string) {
	t.Helper()
	var out, problems bytes.Buffer
	code := progressCompare(t.Context(), arguments, &out, &problems)
	return code, out.String() + problems.String()
}

// tableSums are the lines with a checksum after the last heading.
func tableSums(report string) []string {
	var sums []string
	for line := range strings.Lines(report) {
		if strings.HasPrefix(line, "copy ") && strings.Contains(line, ", of ") || strings.HasPrefix(line, "the union") {
			sums = nil
		}
		if strings.Contains(line, "sha256") {
			sums = append(sums, line)
		}
	}
	return sums
}

func TestTheComparisonKnowsEveryColumnOfTheSchema(t *testing.T) {
	db := newSQLiteProgress(t)
	var tables []string
	for _, shape := range progressShapes {
		tables = append(tables, shape.table)
		rows, err := db.Query(`SELECT name, pk > 0, dflt_value FROM pragma_table_info(?) ORDER BY cid`, shape.table)
		if err != nil {
			t.Fatal(err)
		}
		var held []progressColumn
		for rows.Next() {
			var column progressColumn
			if err := rows.Scan(&column.name, &column.key, &column.fallback); err != nil {
				t.Fatal(err)
			}
			held = append(held, column)
		}
		rows.Close()
		if !slices.Equal(held, shape.columns) {
			t.Errorf("%s has %v, and the comparison knows %v", shape.table, held, shape.columns)
		}
	}
	slices.Sort(tables)
	if want := slices.Sorted(slices.Values(progressTables)); !slices.Equal(tables, want) {
		t.Errorf("the comparison knows %v, want %v", tables, want)
	}
}

func TestTheUnionIsWhatCorrosionMakesOfTheCopies(t *testing.T) {
	_, united := compareCopies(t, corrosionCopy(t, "united"))
	first, second, third := corrosionCopy(t, "first"), corrosionCopy(t, "second"), corrosionCopy(t, "third")
	for _, order := range [][]string{{first, second, third}, {third, second, first}, {second, first, third}} {
		code, report := compareCopies(t, order...)
		if code != copiesDiffer {
			t.Errorf("the code is %d, want %d", code, copiesDiffer)
		}
		if got, want := tableSums(report), tableSums(united); len(want) != len(progressTables) || !slices.Equal(got, want) {
			t.Errorf("the union is\n%s\nwant\n%s", strings.Join(got, ""), strings.Join(want, ""))
		}
	}
}

func TestTheReportSaysWhatAPersonHasToLookAt(t *testing.T) {
	_, report := compareCopies(t, "--show-keys",
		corrosionCopy(t, "first"), corrosionCopy(t, "second"), corrosionCopy(t, "third"))
	_, differences, _ := strings.Cut(report, "copy 1, plays")
	want := `copy 1, plays: 1 rows missing, 0 with other contents, 0 too many
copy 1, play_people: 1 rows missing, 0 with other contents, 0 too many
copy 2, plays: 1 rows missing, 2 with other contents, 1 too many
  look at plays 'metropolis': copy 2 has it, and a newer change deleted it
copy 2, play_people: 1 rows missing, 0 with other contents, 1 too many
  look at play_people 'metropolis' 'person-b': copy 2 has it, and a newer change deleted it
copy 2, recommendation_people: 0 rows missing, 1 with other contents, 0 too many
  look at plays 'nosferatu': only copy 3 has its newest values
  look at play_people 'nosferatu' 'person-b': only copy 3 has its newest values

result: the copies differ
`
	if got := "copy 1, plays" + differences; got != want {
		t.Errorf("the report ends with\n%s\nwant\n%s", got, want)
	}
}

func TestAReportHasNoTitlesAndNoPeople(t *testing.T) {
	_, report := compareCopies(t, corrosionCopy(t, "first"), corrosionCopy(t, "second"),
		corrosionCopy(t, "third", `DELETE FROM plays__crsql_clock`))
	for _, secret := range []string{"metropolis", "nosferatu", "moon", "general", "person-", "press-1", "state.db"} {
		if strings.Contains(report, secret) {
			t.Errorf("the report has %q in it:\n%s", secret, report)
		}
	}
}

func TestEqualCopies(t *testing.T) {
	united := corrosionCopy(t, "united")
	code, report := compareCopies(t, united, corrosionCopy(t, "united"), united)
	if code != copiesEqual || !strings.HasSuffix(report, "result: the copies are equal\n") {
		t.Errorf("the code is %d, and the report\n%s", code, report)
	}
}

// Each change makes a copy that nobody may trust.
func TestACopyWhoseRowsAndRecordsDoNotAgree(t *testing.T) {
	const general = `(SELECT __crsql_key FROM plays__crsql_pks WHERE play = 'the-general')`
	for _, test := range []struct{ name, change, fault string }{
		{"a row without a record", `INSERT INTO plays (play) VALUES ('sunrise')`,
			"plays 'sunrise': the row has no change record"},
		{"a record without its row", `DELETE FROM plays WHERE play = 'nosferatu'`,
			"plays 'nosferatu': the row is not there, and its change records say that it is"},
		{"a row after its deletion", `INSERT INTO plays (play) VALUES ('metropolis')`,
			"plays 'metropolis': the row is there, and its change record says that it was deleted"},
		{"a value without a record", `DELETE FROM plays__crsql_clock WHERE col_name = 'position' AND key = ` + general,
			"plays 'the-general': the column position has a value and no change record"},
		{"a record without a key", `DELETE FROM plays__crsql_pks WHERE play = 'metropolis'`,
			"plays: a change record names no row"},
		{"a column that goes", `UPDATE plays SET watch = 'x' WHERE play = 'nosferatu'`,
			"plays 'nosferatu': the row has a value in the column watch"},
		{"a column of another release", `ALTER TABLE plays ADD COLUMN rating TEXT NOT NULL DEFAULT ''`,
			"plays: this release does not know the column rating"},
		{"a table without records", `DROP TABLE plays__crsql_clock`,
			"plays 'nosferatu': the row has no change record"},
		{"a damaged index", `PRAGMA writable_schema = ON;
UPDATE sqlite_schema SET sql = 'CREATE INDEX plays_watch ON plays (play)' WHERE name = 'plays_watch'`,
			"copy 1, SQLite finds damage in the file"},
	} {
		t.Run(test.name, func(t *testing.T) {
			code, report := compareCopies(t, "--show-keys", corrosionCopy(t, "third", test.change))
			if code != copiesUnproven || !strings.Contains(report, "fault: ") || !strings.Contains(report, test.fault) {
				t.Errorf("the code is %d, want %d with %q, and the report\n%s", code, copiesUnproven, test.fault, report)
			}
		})
	}
}

func TestTwoValuesWithOneVersionAreAFault(t *testing.T) {
	code, report := compareCopies(t, "--show-keys", corrosionCopy(t, "third"),
		corrosionCopy(t, "third", `UPDATE plays SET position = 56 WHERE play = 'nosferatu'`))
	if want := "fault: plays 'nosferatu': two copies have different values in position with one version"; code != copiesUnproven || !strings.Contains(report, want) {
		t.Errorf("the code is %d, want %d with %q, and the report\n%s", code, copiesUnproven, want, report)
	}
}

// A release that adds a column writes no change records for the old rows, and
// a backup from before it does not have the column.
func TestTheDefaultOfALaterColumnIsNoFault(t *testing.T) {
	empty := `UPDATE plays SET position_version = ''; UPDATE plays__crsql_clock SET col_version = 1 WHERE col_name = 'position_version'`
	code, report := compareCopies(t, corrosionCopy(t, "third", empty),
		corrosionCopy(t, "third", empty, `DELETE FROM plays__crsql_clock WHERE col_name = 'position_version'`),
		corrosionCopy(t, "third", empty, `DELETE FROM plays__crsql_clock WHERE col_name = 'position_version'`,
			`ALTER TABLE plays DROP COLUMN position_version`))
	if code != copiesEqual || !strings.Contains(report, "plays.position_version is not in this copy") {
		t.Errorf("the code is %d, and the report\n%s", code, report)
	}
}

// fillDatabase copies the rows of a file into the volume of a Database.
func fillDatabase(t *testing.T, from string, changes ...string) string {
	t.Helper()
	dir := databaseVolume(t, progressSchemaPath)
	db := openFile(filepath.Join(dir, storeFileName), from)
	defer db.Close()
	for _, table := range progressTables {
		changes = append([]string{`INSERT INTO main.` + table + ` SELECT * FROM attached.` + table}, changes...)
	}
	for _, change := range changes {
		if _, err := db.Exec(change); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestADatabaseAgainstTheCopiesOfCorrosion(t *testing.T) {
	first, second, third := corrosionCopy(t, "first"), corrosionCopy(t, "second"), corrosionCopy(t, "third")
	united := corrosionCopy(t, "united")
	for _, test := range []struct {
		name   string
		copies []string
		code   int
		line   string
	}{
		{"all rows", []string{united, fillDatabase(t, united)}, copiesEqual, "result: the copies are equal"},
		{"a row less", []string{united, fillDatabase(t, united, `DELETE FROM plays WHERE play = 'nosferatu'`)},
			copiesDiffer, "copy 2, plays: 1 rows missing, 0 with other contents, 0 too many"},
		{"a row that Corrosion never had", []string{united, fillDatabase(t, united, `INSERT INTO plays (play) VALUES ('sunrise')`)},
			copiesDiffer, "look at plays 'sunrise': copy 2 has it, and the copies of Corrosion never knew it"},
		{"a row that Corrosion deleted", []string{united, fillDatabase(t, united, `INSERT INTO plays (play) VALUES ('metropolis')`)},
			copiesDiffer, "look at plays 'metropolis': copy 2 has it, and a newer change deleted it"},
		{"filled from one copy only", []string{first, second, third, fillDatabase(t, first)},
			copiesDiffer, "copy 4, plays: 1 rows missing, 0 with other contents, 0 too many"},
		{"two Databases", []string{fillDatabase(t, first), fillDatabase(t, united)},
			copiesDiffer, "look at plays 'nosferatu': copy 2 has it, and copy 1 does not"},
	} {
		t.Run(test.name, func(t *testing.T) {
			code, report := compareCopies(t, append([]string{"--show-keys"}, test.copies...)...)
			if code != test.code || !strings.Contains(report, test.line) {
				t.Errorf("the code is %d, want %d with %q, and the report\n%s", code, test.code, test.line, report)
			}
		})
	}
}

func TestALongListOfRowsIsCutUnlessAsked(t *testing.T) {
	many := `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 25)
INSERT INTO plays (play) SELECT 'short-' || i FROM n`
	united := corrosionCopy(t, "united")
	volume := fillDatabase(t, united, many)
	_, short := compareCopies(t, united, volume)
	if strings.Count(short, "never knew it") != rowsShown+1 || !strings.Contains(short, "look at 5 more rows of plays") {
		t.Errorf("the report is\n%s", short)
	}
	if _, all := compareCopies(t, "--all", united, volume); strings.Count(all, "never knew it") != 25 {
		t.Errorf("the report is\n%s", all)
	}
}

// filesBeside lists a directory, with the mode and the time of each file.
func filesBeside(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, info.Mode().String()+" "+entry.Name()+" "+info.ModTime().String())
	}
	return names
}

// A volume can be mounted for reading only, and SQLite would make files beside
// a file that it opens.
func TestTheReadChangesNothingBesideTheFile(t *testing.T) {
	logged := corrosionCopy(t, "third", `PRAGMA journal_mode = WAL`)
	// A connection that stays open keeps the last rows in the log alone.
	held, err := sql.Open("sqlite", logged)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if _, err := held.Exec(`DELETE FROM plays`); err != nil {
		t.Fatal(err)
	}
	quiet := corrosionCopy(t, "third", `PRAGMA journal_mode = WAL`)

	for _, test := range []struct {
		name, path string
		code       int
		says       string
	}{
		{"no log", quiet, copiesEqual, "copy 1, of Corrosion"},
		{"a log with rows", logged, copiesUnproven, "wal_checkpoint"},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := filepath.Dir(test.path)
			if err := os.Chmod(dir, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(dir, 0o700) })
			before := filesBeside(t, dir)
			if code, report := compareCopies(t, test.path); code != test.code || !strings.Contains(report, test.says) {
				t.Errorf("the code is %d, want %d with %q, and the report\n%s", code, test.code, test.says, report)
			}
			if after := filesBeside(t, dir); !slices.Equal(before, after) {
				t.Errorf("the directory has %v, and had %v", after, before)
			}
		})
	}
}

func TestAnAgentAnswersForItsCopy(t *testing.T) {
	path := corrosionCopy(t, "united")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	agent := httptest.NewServer(&sqliteAgent{db: db})
	defer agent.Close()
	if code, report := compareCopies(t, agent.URL+"/", path); code != copiesEqual {
		t.Errorf("the code is %d, and the report\n%s", code, report)
	}
}

// agentThat serves a copy, and lets a test spoil the second answer, which has
// the rows.
func agentThat(t *testing.T, spoils func(w http.ResponseWriter, whole []byte, r *http.Request)) string {
	t.Helper()
	db, err := sql.Open("sqlite", corrosionCopy(t, "united"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	answers := &sqliteAgent{db: db}
	var asked atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if asked.Add(1) == 1 {
			answers.ServeHTTP(w, r)
			return
		}
		held := httptest.NewRecorder()
		answers.ServeHTTP(held, r)
		spoils(w, held.Body.Bytes(), r)
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func TestAnAnswerThatIsNotWholeProvesNothing(t *testing.T) {
	half := func(whole []byte) []byte { return whole[:len(whole)/2] }
	for _, test := range []struct {
		name   string
		spoils func(w http.ResponseWriter, whole []byte, r *http.Request)
		says   string
	}{
		{"the connection breaks in a line", func(w http.ResponseWriter, whole []byte, _ *http.Request) {
			w.Header().Set("Content-Length", strconv.Itoa(len(whole)))
			w.Write(half(whole))
		}, "unexpected EOF"},
		{"it ends well between two rows", func(w http.ResponseWriter, whole []byte, _ *http.Request) {
			w.Write(whole[:bytes.LastIndexByte(half(whole), '\n')+1])
		}, "the answer stopped before its end"},
		{"it stops and the connection stays", func(w http.ResponseWriter, whole []byte, r *http.Request) {
			w.Write(half(whole))
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		}, "it did not answer whole within 1s"},
	} {
		t.Run(test.name, func(t *testing.T) {
			sound, broken := corrosionCopy(t, "united"), agentThat(t, test.spoils)

			code, report := compareCopies(t, "--wait=1s", sound, broken, filepath.Join(t.TempDir(), "missing"))

			if code != copiesUnproven || !strings.Contains(report, "copy 2 was not read: ") || !strings.Contains(report, test.says) ||
				!strings.Contains(report, "copy 3 was not read: ") || strings.Contains(report, "127.0.0.1") {
				t.Errorf("the code is %d, want %d with copies 2 and 3 and %q, and the report\n%s", code, copiesUnproven, test.says, report)
			}
		})
	}
}

func TestWhatTheAgentOfACopySays(t *testing.T) {
	_, report := compareCopies(t, corrosionCopy(t, "united",
		`UPDATE crsql_site_id SET site_id = x'0123456789ABCDEF0123456789ABCDEF' WHERE ordinal = 0`,
		`CREATE TABLE __corro_bookkeeping_gaps (actor_id BLOB, start INTEGER, end INTEGER)`,
		`INSERT INTO __corro_bookkeeping_gaps VALUES (x'01', 4, 6), (x'02', 1, 1)`,
		`CREATE TABLE __corro_seq_bookkeeping (site_id BLOB, db_version INTEGER, start_seq INTEGER)`,
		`INSERT INTO __corro_seq_bookkeeping VALUES (x'01', 9, 0), (x'01', 9, 5)`))
	if want := "copy 1, of Corrosion, site 01234567\n  its agent knows of 5 changes that it does not have\n"; !strings.HasPrefix(report, want) {
		t.Errorf("the report is\n%s\nwant it to begin with\n%s", report, want)
	}
}

func TestWhatACopyCannotHideFromTheComparison(t *testing.T) {
	logged := corrosionCopy(t, "united", `PRAGMA journal_mode = WAL`)
	held, err := sql.Open("sqlite", logged)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if _, err := held.Exec(`DELETE FROM plays__crsql_clock; DELETE FROM plays`); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link.db")
	if err := os.Symlink(logged, link); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ name, copied, says string }{
		{"a log beside the file that a link names", link, "wal_checkpoint"},
		{"a table of a later release", corrosionCopy(t, "united", `CREATE TABLE play_marks (play TEXT)`),
			"fault: copy 2, this release does not know the table play_marks"},
		{"a value with a NUL", corrosionCopy(t, "united", `UPDATE plays SET phase = 'a' || char(0) || 'b' WHERE play = 'nosferatu'`),
			"a value has a NUL or a separator in it"},
		{"a value with a separator", corrosionCopy(t, "united", `UPDATE plays SET phase = 'a' || char(31) || 'b' WHERE play = 'nosferatu'`),
			"a value has a NUL or a separator in it"},
		{"a deleted row with a separator in its key", corrosionCopy(t, "united",
			`UPDATE play_people__crsql_pks SET person = 'a' || char(31) || 'b' WHERE __crsql_key = (SELECT max(__crsql_key) FROM play_people__crsql_pks)`),
			"a value has a NUL or a separator in it"},
	} {
		t.Run(test.name, func(t *testing.T) {
			code, report := compareCopies(t, corrosionCopy(t, "united"), test.copied)
			if code != copiesUnproven || !strings.Contains(report, test.says) {
				t.Errorf("the code is %d, want %d with %q, and the report\n%s", code, copiesUnproven, test.says, report)
			}
		})
	}
}

func TestAVolumeThatNoAgentHasOpenIsLeftAlone(t *testing.T) {
	dir := fillDatabase(t, corrosionCopy(t, "united"))
	for _, left := range []string{"-shm", "-wal"} {
		if err := os.Remove(filepath.Join(dir, storeFileName+left)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
	}
	before := filesBeside(t, dir)
	code, report := compareCopies(t, dir)
	if code != copiesUnproven || !strings.Contains(report, "no agent has a Database open in this directory") {
		t.Errorf("the code is %d, want %d, and the report\n%s", code, copiesUnproven, report)
	}
	if after := filesBeside(t, dir); !slices.Equal(after, before) {
		t.Errorf("the directory has %q, want %q", after, before)
	}
}

func TestAnErrorNamesNoPathAndNoHost(t *testing.T) {
	wrap := func(err error) error {
		return &url.Error{Op: "Post", URL: "http://private-name:8081/v1/queries", Err: &net.OpError{Op: "dial", Net: "tcp", Err: err}}
	}
	for _, err := range []error{
		&fs.PathError{Op: "open", Path: "/private-name", Err: fs.ErrPermission},
		wrap(syscall.ECONNREFUSED),
		wrap(&net.DNSError{Err: "no such host", Name: "private-name", Server: "private-name:53"}),
		&url.Error{Op: "Post", URL: "http://private-name:8081/v1/queries", Err: io.ErrUnexpectedEOF},
	} {
		if text := pathless(err).Error(); strings.Contains(text, "private-name") {
			t.Errorf("the error says %q", text)
		}
	}
}

func TestWhatIsNoCopy(t *testing.T) {
	refuses := httptest.NewServer(http.NotFoundHandler())
	defer refuses.Close()
	noise := filepath.Join(t.TempDir(), "noise")
	if err := os.WriteFile(noise, []byte("no database, but long enough to be one if anybody asked"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name      string
		arguments []string
		says      string
	}{
		{"nothing", nil, "usage:"},
		{"an unknown flag", []string{"--write", noise}, "usage:"},
		{"no file", []string{filepath.Join(t.TempDir(), "private-name")}, "copy 1 was not read: lstat: no such file"},
		{"another file", []string{corrosionCopy(t, "united"), noise}, "copy 2 was not read: "},
		{"no records and no agent", []string{writeCopy(t)}, "this is no copy of a store"},
		{"none of the tables", []string{writeCopy(t, `CREATE TABLE liken_state (site INTEGER)`,
			`DROP TABLE plays; DROP TABLE play_people; DROP TABLE play_aliases; DROP TABLE recommendations; DROP TABLE recommendation_aliases; DROP TABLE recommendation_people`)},
			"none of the tables"},
		{"no agent", []string{refuses.URL}, "copy 1 was not read: "},
		{"a wait that is none", []string{"--wait=soon", noise}, "usage:"},
	} {
		t.Run(test.name, func(t *testing.T) {
			code, report := compareCopies(t, test.arguments...)
			if code != copiesUnproven || !strings.Contains(report, test.says) || strings.Contains(report, "private-name") {
				t.Errorf("the code is %d, want %d with %q, and the report\n%s", code, copiesUnproven, test.says, report)
			}
		})
	}
}
