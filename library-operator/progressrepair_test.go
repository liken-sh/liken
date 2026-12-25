package main

import (
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// The agent of these tests wrote every change itself, and each copy has reached
// version 9 of it.
const reachedNine = `CREATE TABLE IF NOT EXISTS crsql_db_versions (site_id BLOB PRIMARY KEY, db_version INTEGER);
INSERT INTO crsql_db_versions SELECT site_id, 9 FROM crsql_site_id;
UPDATE plays__crsql_clock SET db_version = 9, site_id = 0; UPDATE play_people__crsql_clock SET db_version = 9, site_id = 0`

const loseNosferatu = `DELETE FROM play_people__crsql_clock WHERE key IN (SELECT __crsql_key FROM play_people__crsql_pks WHERE play = 'nosferatu');
DELETE FROM play_people__crsql_pks WHERE play = 'nosferatu'; DELETE FROM play_people WHERE play = 'nosferatu'`

func repairOf(t *testing.T, copies ...string) (int, []string, string) {
	t.Helper()
	var out, problems strings.Builder
	code := progressCompare(t.Context(), append([]string{"--repair=2"}, copies...), &out, &problems)
	var statements []string
	if code == copiesEqual {
		if err := json.Unmarshal([]byte(out.String()), &statements); err != nil {
			t.Fatalf("the output is no list of statements: %v\n%s", err, out.String())
		}
	}
	return code, statements, problems.String()
}

func TestARepairCarriesTheOriginOfEachCell(t *testing.T) {
	whole := corrosionCopy(t, "united", reachedNine)
	short := corrosionCopy(t, "united", reachedNine, loseNosferatu)

	code, statements, said := repairOf(t, whole, short)

	if code != copiesEqual || !strings.Contains(said, "copy 2 lacks changes of 1 row of play_people") {
		t.Fatalf("the code is %d, and the command says %s", code, said)
	}
	want := []string{`INSERT INTO crsql_changes ("table", pk, cid, val, col_version, db_version, site_id, cl, seq, ts)` +
		` SELECT 'play_people', crsql_pack_columns('nosferatu', 'person-b'), '-1', NULL, 1, 9, x'00000000000000000000000000000001', 1, 0, '0'` +
		` WHERE 9 <= (SELECT db_version FROM crsql_db_versions WHERE site_id = x'00000000000000000000000000000001')`}
	if !slices.Equal(statements, want) {
		t.Errorf("the statements are\n%s\nwant\n%s", strings.Join(statements, "\n"), strings.Join(want, "\n"))
	}
}

func TestARepairNamesOnlyWhatTheCopyLacks(t *testing.T) {
	older := `UPDATE plays SET position = 1 WHERE play = 'nosferatu';
UPDATE plays__crsql_clock SET col_version = 1 WHERE col_name = 'position' AND key = (SELECT __crsql_key FROM plays__crsql_pks WHERE play = 'nosferatu')`
	newer := strings.ReplaceAll(strings.ReplaceAll(older, "position = 1", "position = 2"), "col_version = 1", "col_version = 2")

	_, statements, _ := repairOf(t, corrosionCopy(t, "united", reachedNine, newer), corrosionCopy(t, "united", reachedNine, older))

	if len(statements) != 1 || !strings.Contains(statements[0], "crsql_pack_columns('nosferatu'), 'position', 2, 2, 9,") {
		t.Errorf("the statements are %q, want the one newer position", statements)
	}
	if _, none, _ := repairOf(t, corrosionCopy(t, "united", reachedNine), corrosionCopy(t, "united", reachedNine)); len(none) != 0 {
		t.Errorf("the statements for an equal copy are %q", none)
	}
}

// The row was deleted and made again, and the copy missed both. Every cell then
// needs the new causal length, also one whose version and value are the same.
func TestARepairOfARowThatCameBack(t *testing.T) {
	first := `DELETE FROM plays__crsql_clock WHERE col_name = '-1' AND key = (SELECT __crsql_key FROM plays__crsql_pks WHERE play = 'the-general')`

	_, statements, said := repairOf(t, corrosionCopy(t, "united", reachedNine), corrosionCopy(t, "united", reachedNine, first))

	if len(statements) != 17 {
		t.Fatalf("there are %d statements, want the 17 cells of the row, and the command says %s", len(statements), said)
	}
	for _, each := range statements {
		if !strings.Contains(each, "crsql_pack_columns('the-general')") || !strings.Contains(each, "x'00000000000000000000000000000001', 3,") {
			t.Errorf("the statement has another row or not the causal length 3: %s", each)
		}
	}
}

func TestARepairLeavesOutWhatCanStillArrive(t *testing.T) {
	code, statements, said := repairOf(t, corrosionCopy(t, "united", reachedNine),
		corrosionCopy(t, "united", reachedNine, loseNosferatu, `UPDATE crsql_db_versions SET db_version = 8`))
	if code != copiesEqual || len(statements) != 0 || !strings.Contains(said, "1 row of play_people are left out") {
		t.Errorf("the code is %d with %q, and the command says %s", code, statements, said)
	}
}

func TestWhatCannotBeRepaired(t *testing.T) {
	whole := corrosionCopy(t, "united", reachedNine)
	setBoth := func(library, version string) string {
		return `UPDATE plays SET library = '` + library + `' WHERE play = 'nosferatu';
UPDATE plays__crsql_clock SET col_version = ` + version + ` WHERE col_name = 'library' AND key = (SELECT __crsql_key FROM plays__crsql_pks WHERE play = 'nosferatu')`
	}
	for _, test := range []struct {
		name   string
		copies []string
		says   string
	}{
		{"a Database", []string{whole, fillDatabase(t, corrosionCopy(t, "united"))}, "copy 2 is not of Corrosion"},
		{"a copy with a fault", []string{whole, corrosionCopy(t, "united", reachedNine, `DELETE FROM plays__crsql_clock`)}, "copy 2 has a fault"},
		{"two values with one version", []string{corrosionCopy(t, "united", reachedNine, setBoth("one", "7")),
			corrosionCopy(t, "united", reachedNine, setBoth("two", "7"))}, "different values with one version"},
		{"no copy has a whole row", []string{corrosionCopy(t, "united", reachedNine, setBoth("one", "7")),
			corrosionCopy(t, "united", reachedNine, strings.ReplaceAll(setBoth("one", "7"), "library", "player"))}, "no copy has a row of plays with all of its newest values"},
		{"a writer that no copy knows", []string{corrosionCopy(t, "united", reachedNine, `UPDATE play_people__crsql_clock SET site_id = 5`),
			corrosionCopy(t, "united", reachedNine, loseNosferatu)}, "no copy has a row of play_people"},
		{"no such copy", []string{whole}, "usage:"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if code, statements, said := repairOf(t, test.copies...); code != copiesUnproven || len(statements) > 0 || !strings.Contains(said, test.says) {
				t.Errorf("the code is %d with %q, want %d with %q, and the command says %s", code, statements, copiesUnproven, test.says, said)
			}
		})
	}
}

// The list can be old when the agent gets it. A copy on a new disk has reached no
// version, and an insert would tell its agent that it has.
func TestARepairWritesNothingWhereTheChangeCanStillArrive(t *testing.T) {
	_, statements, _ := repairOf(t, corrosionCopy(t, "united", reachedNine), corrosionCopy(t, "united", reachedNine, loseNosferatu))
	for name, test := range map[string]struct {
		reached string
		want    int
	}{
		"the copy that the list is for": {`INSERT INTO crsql_db_versions VALUES (x'00000000000000000000000000000001', 9)`, 1},
		"a copy that is behind":         {`INSERT INTO crsql_db_versions VALUES (x'00000000000000000000000000000001', 8)`, 0},
		"a new disk":                    {`SELECT 1`, 0},
	} {
		t.Run(name, func(t *testing.T) {
			// The extension of Corrosion is not in this program, so a table takes the
			// place of its virtual one.
			db, err := sql.Open("sqlite", ":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			db.SetMaxOpenConns(1)
			for _, setup := range append([]string{
				`CREATE TABLE crsql_db_versions (site_id BLOB PRIMARY KEY, db_version INTEGER)`,
				`CREATE TABLE crsql_changes ("table", pk, cid, val, col_version, db_version, site_id, cl, seq, ts)`,
				test.reached,
			}, strings.ReplaceAll(statements[0], "crsql_pack_columns", "concat")) {
				if _, err := db.Exec(setup); err != nil {
					t.Fatalf("%s: %v", setup, err)
				}
			}
			var got int
			if err := db.QueryRow(`SELECT count(*) FROM crsql_changes`).Scan(&got); err != nil || got != test.want {
				t.Errorf("the list wrote %d changes with the error %v, want %d", got, err, test.want)
			}
		})
	}
}
