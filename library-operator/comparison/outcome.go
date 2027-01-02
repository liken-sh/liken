package main

// outcome.go reads what a run left: each row of the catalog, each file of the
// volumes, and what each container did. An outcome is plain data, so one can
// be written to a file and compared with a later run.

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// outcome is what a comparison compares.
type outcome struct {
	Steps  []stepOutcome                           `json:"steps"`
	Tables map[string]map[string]map[string]string `json:"tables"` // table, key, column
	Files  map[string]file                         `json:"files"`
}

// stepOutcome is what one container did.
type stepOutcome struct {
	Name     string   `json:"name"`
	Code     int      `json:"code"`
	Requests []string `json:"requests,omitempty"`
	Messages []string `json:"messages,omitempty"`
	Tools    []string `json:"tools,omitempty"`
	// What the container says about a failure of its phase, which the close
	// container puts in the status of the Library. Its exit code is 0 then.
	Failure string `json:"failure,omitempty"`
	// The lines of the log that have a name of the library.
	Named []string `json:"named,omitempty"`

	used ended
}

type file struct {
	Kind    string `json:"kind"`
	Mode    string `json:"mode"`
	Owner   string `json:"owner"`
	Time    string `json:"time,omitempty"`
	Content string `json:"content,omitempty"`

	exact time.Time // for the check that a second run writes nothing
}

// The clock of a run stands still, but the kernel gives a file that a program
// writes the real time. Every time that the generator gives a file is before
// this span, and the clock of a run is after it, so a time in the span is that
// of a file that a program wrote.
var (
	writtenFrom  = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	writtenUntil = time.Date(2029, 12, 1, 0, 0, 0, 0, time.UTC)
)

const (
	inThisRun     = "written in this run"
	beforeThisRun = "written before this run"
)

// written says when a file was written, in words where a program wrote it:
// in this run, or before it. A run starts at began.
func written(at, began time.Time) string {
	switch {
	case at.Before(writtenFrom) || at.After(writtenUntil):
		return at.UTC().Format(time.RFC3339Nano)
	case at.Before(began):
		return beforeThisRun
	}
	return inThisRun
}

// numbered is a number as the comparison sees it. A number that is a time in
// the span above is the time of a file, in one of four units.
func numbered(text string, began time.Time) string {
	n, err := strconv.ParseInt(text, 10, 64)
	if err != nil || n < writtenFrom.Unix() {
		return text
	}
	for _, unit := range []int64{1e9, 1e6, 1e3, 1} {
		if n < math.MaxInt64/unit {
			if at := time.Unix(0, n*unit); at.After(writtenFrom) && at.Before(writtenUntil) {
				return "a time " + written(at, began)
			}
		}
	}
	return text
}

// reader is a catalog, or a transaction of it.
type reader interface {
	Query(text string, arguments ...any) (*sql.Rows, error)
}

// A tally of how long the requests took is a measurement, and no two runs have
// the same one. The comparison only checks that it is there.
const (
	measuredMetric = "_seconds"
	measured       = "a measured time"
)

// quoted writes a text, and a time of a file as what it says about the file.
func quoted(text string, began time.Time) string {
	if at, err := time.Parse(time.RFC3339Nano, text); err == nil && at.After(writtenFrom) && at.Before(writtenUntil) {
		return "a time " + written(at, began)
	}
	return strconv.Quote(text)
}

// readTables reads every table that the schema names. The tables whose names
// start with liken_ belong to sqlite-operator.
func readTables(db reader, began time.Time) (map[string]map[string]map[string]string, error) {
	tables := map[string]map[string]map[string]string{}
	names, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'liken\_%' ESCAPE '\' AND name NOT LIKE 'sqlite\_%' ESCAPE '\'`)
	if err != nil {
		return nil, err
	}
	var found []string
	for names.Next() {
		var name string
		if err := names.Scan(&name); err != nil {
			return nil, err
		}
		found = append(found, name)
	}
	if err := names.Close(); err != nil {
		return nil, err
	}
	for _, name := range found {
		if tables[name], err = readTable(db, name, began); err != nil {
			return nil, fmt.Errorf("reading %s: %w", name, err)
		}
	}
	return tables, nil
}

func readTable(db reader, name string, began time.Time) (map[string]map[string]string, error) {
	keys := map[string]bool{}
	info, err := db.Query(`SELECT name FROM pragma_table_info(?) WHERE pk > 0`, name)
	if err != nil {
		return nil, err
	}
	for info.Next() {
		var column string
		if err := info.Scan(&column); err != nil {
			return nil, err
		}
		keys[column] = true
	}
	_ = info.Close()
	rows, err := db.Query(`SELECT * FROM "` + name + `"`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	held := map[string]map[string]string{}
	for rows.Next() {
		values, into := make([]any, len(columns)), make([]any, len(columns))
		for at := range values {
			into[at] = &values[at]
		}
		if err := rows.Scan(into...); err != nil {
			return nil, err
		}
		row, key := map[string]string{}, []string{}
		for at, column := range columns {
			row[column] = cellText(values[at], began)
			if keys[column] {
				key = append(key, columnText(values[at], began))
			}
		}
		if name == "tallies" && strings.HasSuffix(row["metric"], measuredMetric+`"`) {
			row["value"] = measured
		}
		held[strings.Join(key, " ")] = row
	}
	return held, rows.Err()
}

// columnText writes a value with its type, and JSON by its value.
func columnText(value any, began time.Time) string {
	switch held := value.(type) {
	case nil:
		return "null"
	case int64:
		return numbered(strconv.FormatInt(held, 10), began)
	case float64:
		return "real " + strconv.FormatFloat(held, 'g', -1, 64)
	case []byte:
		return "blob " + hex.EncodeToString(held)
	case string:
		if text, isJSON := jsonByValue([]byte(held), began); isJSON {
			return "json " + text
		}
		return quoted(held, began)
	}
	return fmt.Sprintf("%T %v", value, value)
}

// cellText writes the value of a column, and after formMark how the bytes of
// its JSON are. Another order of the names or "7.0" for "7" is no other value,
// but a program that writes it changes the row, and every copy of the catalog
// gets the row again.
func cellText(value any, began time.Time) string {
	text := columnText(value, began)
	if held, isText := value.(string); isText && strings.HasPrefix(text, "json ") {
		return text + formMark + jsonForm(held, began)
	}
	return text
}

const formMark = "\x00"

// jsonForm is the text of a document as it stands, with "a time" for each
// time that says when a program wrote a file.
func jsonForm(text string, began time.Time) string {
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var form strings.Builder
	last := 0
	for {
		token, err := decoder.Token()
		if err != nil {
			return form.String() + text[last:]
		}
		end := int(decoder.InputOffset())
		piece := text[last:end]
		last = end
		switch token.(type) {
		case json.Number, string:
			if strings.HasPrefix(plainText(token, began), "a time ") {
				// What stands before the value is a comma or a colon, with spaces.
				piece = piece[:len(piece)-len(strings.TrimLeft(piece, " \t\r\n,:"))] + "a time"
			}
		}
		form.WriteString(piece)
	}
}

// jsonByValue writes an object or a list with its names in order.
func jsonByValue(data []byte, began time.Time) (string, bool) {
	value, isJSON := jsonValue(data)
	if !isJSON {
		return "", false
	}
	return plainText(value, began), true
}

// jsonValue reads an object or a list.
func jsonValue(data []byte) (value any, isJSON bool) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || (trimmed[0] != '{' && trimmed[0] != '[') {
		return nil, false
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.UseNumber()
	if decoder.Decode(&value) != nil || decoder.More() {
		return nil, false
	}
	return value, true
}

// plainText writes a decoded document in one form.
func plainText(value any, began time.Time) string {
	switch held := value.(type) {
	case map[string]any:
		names := make([]string, 0, len(held))
		for name := range held {
			names = append(names, name)
		}
		sort.Strings(names)
		parts := make([]string, len(names))
		metric, _ := held["metric"].(string)
		for at, name := range names {
			if name == "value" && strings.HasSuffix(metric, measuredMetric) {
				parts[at] = `"value":` + measured
				continue
			}
			parts[at] = strconv.Quote(name) + ":" + plainText(held[name], began)
		}
		return "{" + strings.Join(parts, ",") + "}"
	case []any:
		parts := make([]string, len(held))
		for at, one := range held {
			parts[at] = plainText(one, began)
		}
		return "[" + strings.Join(parts, ",") + "]"
	case json.Number:
		if n, err := held.Float64(); err == nil && strings.ContainsAny(held.String(), ".eE") {
			return strconv.FormatFloat(n, 'g', -1, 64)
		}
		return numbered(held.String(), began)
	case int:
		return numbered(strconv.Itoa(held), began)
	case float64:
		return strconv.FormatFloat(held, 'g', -1, 64)
	case string:
		return quoted(held, began)
	case time.Time:
		return written(held, began)
	}
	return fmt.Sprint(value)
}

// The longest text that an outcome holds in full. Of a longer file, or one
// that is no text, it holds the SHA-256.
const longestText = 64 << 10

// readFiles reads the tree at root into files, under a name for the tree.
func readFiles(files map[string]file, name, root string, began time.Time) error {
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		user, group := ownerOf(info)
		one := file{Kind: "file", Mode: info.Mode().String(), Owner: fmt.Sprintf("%d:%d", user, group),
			Time: written(info.ModTime(), began), exact: info.ModTime()}
		switch {
		case info.IsDir():
			one.Kind = "directory"
		case info.Mode()&fs.ModeSymlink != 0:
			one.Kind = "link"
			one.Content, _ = os.Readlink(path)
		case info.Mode().IsRegular():
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			one.Content = contentText(path, data, began)
		default:
			one.Kind = "special"
		}
		relative, _ := filepath.Rel(root, path)
		files[strconv.QuoteToGraphic(filepath.Join(name, relative))] = one
		return nil
	})
}

func ownerOf(info fs.FileInfo) (user, group int) {
	owner := info.Sys().(*syscall.Stat_t)
	return int(owner.Uid), int(owner.Gid)
}

func contentText(path string, data []byte, began time.Time) string {
	if filepath.Ext(path) == ".yaml" {
		var value any
		if yaml.Unmarshal(data, &value) == nil && value != nil {
			return "yaml " + plainText(value, began)
		}
	}
	if len(data) <= longestText && utf8.Valid(data) && !bytes.Contains(data, []byte{0}) && !bytes.Contains(data, probeMark) {
		return fmt.Sprintf("%d bytes: %s", len(data), data)
	}
	sum := sha256.Sum256(data)
	return fmt.Sprintf("%d bytes, sha256 %s", len(data), hex.EncodeToString(sum[:]))
}
