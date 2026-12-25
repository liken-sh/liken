package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
)

const eachType = `SELECT 9223372036854775807 AS big, 1.0 AS "real", 'a "b",
	c' AS text, x'00ff' AS blob, NULL AS none, '' AS empty`

func TestTheFormats(t *testing.T) {
	w := newWorld(t)
	dir, _ := w.copy("")
	w.keeper("node-1", true, dir)
	for _, tc := range []struct{ format, sql, want string }{
		{"json", eachType, "[\n  {\"big\": 9223372036854775807, \"real\": 1.0, \"text\": \"a \\\"b\\\",\\n\\tc\", \"blob\": {\"blob\":\"00ff\"}, \"none\": null, \"empty\": \"\"}\n]\n"},
		{"csv", eachType, "big,real,text,blob,none,empty\n9223372036854775807,1.0,\"a \"\"b\"\",\n\tc\",x'00ff',,\"\"\n"},
		{"table", eachType, "BIG                   REAL   TEXT          BLOB      NONE   EMPTY\n9223372036854775807   1.0    a \"b\",\\n\\tc   x'00ff'   NULL   \n"},
		{"json", "SELECT 1 AS a UNION ALL SELECT 2", "[\n  {\"a\": 1},\n  {\"a\": 2}\n]\n"},
		{"json", "SELECT 1 AS a WHERE false", "[]\n"},
		{"csv", "SELECT 1 AS a WHERE false", "a\n"},
		{"table", "SELECT 1 AS a WHERE false", "A\n"},
		{"table", `SELECT char(27) || '[2J \ é' AS a`, "A\n\\x1b[2J \\ é\n"},
	} {
		t.Run(tc.format, func(t *testing.T) {
			out, _, err := w.run("", "query", "progress", tc.sql, "-o", tc.format)
			check(t, err)
			if out != tc.want {
				t.Errorf("the output is\n%q\nwant\n%q", out, tc.want)
			}
			if tc.format == "json" && !json.Valid([]byte(out)) {
				t.Error("the output is not JSON")
			}
		})
	}
	_, _, err := w.run("", "query", "progress", "SELECT 1 AS a, 2 AS a", "-o", "json")
	failsWith(t, err, `two columns have the name "a"`)
}

func TestALargeTable(t *testing.T) {
	w := newWorld(t)
	dir, _ := w.copy(`WITH RECURSIVE i(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM i LIMIT 5000) INSERT INTO plays SELECT printf('%05d', i), i FROM i`)
	w.keeper("node-1", true, dir)
	out, _, err := w.run("", "query", "progress", "SELECT * FROM plays ORDER BY id")
	check(t, err)
	if lines := strings.Split(strings.TrimSpace(out), "\n"); len(lines) != 5001 || strings.Join(strings.Fields(lines[5000]), " ") != "05000 5000" {
		t.Errorf("the table has %d lines, and ends with %q", len(lines), lines[len(lines)-1])
	}
}

func TestTheSQLFromTheStandardInput(t *testing.T) {
	w := newWorld(t)
	dir, _ := w.copy(`INSERT INTO plays VALUES ('film-1', 7)`)
	w.keeper("node-1", true, dir)
	out, _, err := w.run("-- the last position\nSELECT position FROM plays;\n", "query", "progress")
	check(t, err)
	if out != "POSITION\n7\n" {
		t.Errorf("the output is %q", out)
	}
	_, _, err = w.run(" \n", "query", "progress")
	failsWith(t, err, "no SQL given")
	_, _, err = w.run("SELECT 1 "+strings.Repeat(" ", 1<<20), "query", "progress")
	failsWith(t, err, "the SQL is too long")
}

func TestWhatThePodRefuses(t *testing.T) {
	w := newWorld(t)
	dir, _ := w.copy("")
	w.keeper("node-1", true, dir)
	_, _, err := w.run("", "query", "progress", "DELETE FROM plays")
	failsWith(t, err, "reading the copy of the node node-1 in the pod keeper-node-1 of the namespace example: only a statement that reads")
}

func TestCatchUp(t *testing.T) {
	w := newWorld(t)
	dir, _ := w.copy("")
	w.keeper("node-1", true, dir)
	var requests []string
	w.exec = func(ctx context.Context, at place, stdin io.Reader, stdout, stderr io.Writer) error {
		request := make([]byte, 4096)
		n, err := stdin.Read(request)
		requests = append(requests, string(request[:n]))
		return err
	}
	for _, args := range []string{"query progress x", "query progress x --catch-up", "backup progress", "backup progress --catch-up=false"} {
		w.run("", strings.Fields(args)...)
	}
	want := `[{"query":"x"} {"catchUp":true,"query":"x"} {"catchUp":true,"backup":true} {"backup":true}]`
	if got := strings.ReplaceAll(fmt.Sprint(requests), "\n", ""); got != want {
		t.Errorf("the requests are %s, want %s", got, want)
	}
}

// TestAnAnswerThatEndsEarly has a connection that breaks without an error.
func TestAnAnswerThatEndsEarly(t *testing.T) {
	w := newWorld(t)
	w.keeper("node-1", true, "")
	for _, answer := range []string{"", `{"columns":["a"]}` + "\n", `{"columns":["a"]}` + "\n" + `{"row":[1]}` + "\n", `{"columns":["a"]}` + "\n" + `{"end":{"ro`} {
		w.exec = func(_ context.Context, _ place, _ io.Reader, stdout, _ io.Writer) error {
			_, err := io.WriteString(stdout, answer)
			return err
		}
		for _, format := range []string{"table", "json", "csv"} {
			out, _, err := w.run("", "query", "progress", "SELECT 1", "-o", format)
			failsWith(t, err, "ended before it was complete")
			if format == "json" && json.Valid([]byte(out)) {
				t.Errorf("half an answer is valid JSON: %q", out)
			}
		}
	}
}

// TestAnAnswerOfAnotherRelease has a pod that does not speak this protocol.
func TestAnAnswerOfAnotherRelease(t *testing.T) {
	w := newWorld(t)
	w.keeper("node-1", true, "")
	for answer, want := range map[string]string{
		"POSITION\n7\n": "from another release than this plugin",
		`{"columns":["a"]}` + "\n" + `{"row":[1,2]}` + "\n":        "2 values for 1 columns",
		`{"columns":["a"]}` + "\n" + `{"row":[{"text":1}]}` + "\n": "",
	} {
		w.exec = func(_ context.Context, _ place, _ io.Reader, stdout, _ io.Writer) error {
			_, err := io.WriteString(stdout, answer)
			return err
		}
		_, _, err := w.run("", "query", "progress", "SELECT 1")
		failsWith(t, err, want)
	}
}

// TestALongComplaint has a pod that never stops with its errors. client-go
// copies them with io.Copy.
func TestALongComplaint(t *testing.T) {
	w := newWorld(t)
	w.keeper("node-1", true, "")
	w.exec = func(_ context.Context, _ place, _ io.Reader, _, stderr io.Writer) error {
		_, err := io.Copy(stderr, struct{ io.Reader }{strings.NewReader("sqlite-operator: broken " + strings.Repeat("x", 1<<20))})
		return err
	}
	_, _, err := w.run("", "query", "progress", "SELECT 1")
	failsWith(t, err, "the namespace example: broken xxx")
	if n := len(err.Error()); n > 2*mostSaid {
		t.Errorf("the error has %d bytes", n)
	}
}

// TestTheSQLOfAPerson has somebody who types it and then Ctrl-D.
func TestTheSQLOfAPerson(t *testing.T) {
	w := newWorld(t)
	dir, _ := w.copy(`INSERT INTO plays VALUES ('film-1', 7)`)
	w.keeper("node-1", true, dir)
	person, keyboard := terminal(t)
	_, err := io.WriteString(person, "SELECT position FROM plays;\n\x04")
	check(t, err)
	w.stdin = keyboard
	out, said, err := w.run("", "query", "progress")
	check(t, err)
	if out != "POSITION\n7\n" || !strings.Contains(said, "End it with Ctrl-D") {
		t.Errorf("the plugin printed %q, and said %q", out, said)
	}
}
