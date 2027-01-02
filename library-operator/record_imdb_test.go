package main

// What these tests prove: the answers in programs/testdata/imdb, and the
// letters in programs/src/letters, are those of this program. RECORD=1 writes
// them.

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// A part of an input that stands there more than once, so a long line is
// short in the file.
type recordedPart struct {
	Text  string `json:"text"`
	Times int    `json:"times"`
}

func once(text string) []recordedPart { return []recordedPart{{text, 1}} }

func partsOf(parts []recordedPart) string {
	var text strings.Builder
	for _, part := range parts {
		text.WriteString(strings.Repeat(part.Text, part.Times))
	}
	return text.String()
}

func TestTheRecordedDatasetRowsAreCurrent(t *testing.T) {
	type answer struct {
		Parts []recordedPart `json:"parts"`
		// The cells of each row, or the length of a cell with more than 100 bytes.
		Rows   [][]string `json:"rows"`
		Failed bool       `json:"failed"`
	}
	inputs := [][]recordedPart{
		nil,
		once("\n"),
		once("tconst\tvalue"),
		once("tconst\tvalue\n"),
		once("tconst\tvalue\ntt1\t7.9\n"),
		once("tconst\tvalue\ntt1\t7.9"),
		once("tconst\tvalue\r\ntt1\t7.9\r\n"),
		once("tconst\n\ntt1\t\\N\t\t\n\t\n"),
		once("tconst\ntt1\t\r\r\n"),
		once("tconst\ntt1\ta\rb\n"),
		once("tconst\ntt1\t\\n\t\\N \tx\\N\n"),
		once("tconst\ntt1\tPort d'hiver \u00e9 \u6771\u4eac\n"),
		{{"h\n", 1}, {"tt1\tx\n", 20000}},
		{{"h\ntt1\t", 1}, {"a", 65536 - 5}, {"\ntt2\tb\n", 1}},
		{{"h\ntt1\t", 1}, {"a", 65536 - 4}, {"\ntt2\tb\n", 1}},
		{{"h\ntt1\t", 1}, {"a", 300000}, {"\tend\ntt2\tb", 1}},
		// The longest line that is read, with its newline, and one byte more.
		{{"h\ntt1\t", 1}, {"a", 1<<20 - 5}, {"\ntt2\tb\n", 1}},
		{{"h\ntt1\t", 1}, {"a", 1<<20 - 4}, {"\ntt2\tb\n", 1}},
		// The same without a newline at the end.
		{{"h\ntt1\t", 1}, {"a", 1<<20 - 5}},
		{{"h\ntt1\t", 1}, {"a", 1<<20 - 4}},
		// A header counts too.
		{{"h", 1<<20 - 1}, {"\ntt1\n", 1}},
		{{"h", 1 << 20}, {"\ntt1\n", 1}},
	}
	answers := make([]answer, 0, len(inputs))
	for _, parts := range inputs {
		made := answer{Parts: parts, Rows: [][]string{}}
		err := readDatasetRows(strings.NewReader(partsOf(parts)), func(cells [][]byte) {
			// The cells of the long input are the same in every row.
			if len(made.Rows) >= 20 {
				made.Rows = append(made.Rows[:19], []string{"and more"})
				return
			}
			row := []string{}
			for index := range cells {
				cell := datasetCell(cells, index)
				if len(cell) > 100 {
					cell = fmt.Sprintf("%d bytes", len(cell))
				}
				row = append(row, cell)
			}
			made.Rows = append(made.Rows, row)
		})
		if made.Failed = err != nil; made.Failed {
			made.Rows = [][]string{}
		}
		answers = append(answers, made)
	}
	keepRecorded(t, "imdb/rows.json", answers)
}

func TestTheRecordedDatasetFilesAreCurrent(t *testing.T) {
	type answer struct {
		Name   string   `json:"name"`
		File   string   `json:"file"`
		First  []string `json:"first"`
		Failed bool     `json:"failed"`
	}
	zipped := func(text string) []byte {
		var held bytes.Buffer
		writer := gzip.NewWriter(&held)
		_, _ = writer.Write([]byte(text))
		_ = writer.Close()
		return held.Bytes()
	}
	whole := zipped("tconst\tvalue\ntt1\t7.9\ntt2\t6.4\n")
	changed := bytes.Clone(whole)
	changed[len(changed)-6] ^= 1
	short := bytes.Clone(whole)
	short[len(short)-1] ^= 1
	files := []struct {
		name string
		file []byte
	}{
		{"whole", whole},
		{"two members", append(bytes.Clone(whole), zipped("tt3\t5.0\n")...)},
		{"an empty member", append(bytes.Clone(whole), zipped("")...)},
		{"zeros after the end", append(bytes.Clone(whole), 0, 0, 0)},
		{"text after the end", append(bytes.Clone(whole), "<html>"...)},
		{"one byte after the end", append(bytes.Clone(whole), 0x1f)},
		{"half of the next header", append(bytes.Clone(whole), whole[:5]...)},
		{"no last byte", whole[:len(whole)-1]},
		{"no checksum", whole[:len(whole)-8]},
		{"half", whole[:len(whole)/2]},
		{"a header alone", whole[:10]},
		{"another checksum", changed},
		{"another length", short},
		{"nothing", []byte{}},
		{"text", []byte("tconst\tvalue\n")},
	}
	answers := make([]answer, 0, len(files))
	for _, one := range files {
		made := answer{Name: one.name, File: base64.StdEncoding.EncodeToString(one.file), First: []string{}}
		err := readGzippedRows(bytes.NewReader(one.file), func(cells [][]byte) {
			made.First = append(made.First, datasetCell(cells, 0))
		})
		if made.Failed = err != nil; made.Failed {
			made.First = []string{}
		}
		answers = append(answers, made)
	}
	keepRecorded(t, "imdb/files.json", answers)
}

// A person as the credits of IMDb name them.
type recordedCredit struct {
	Name string `json:"name"`
	Role string `json:"role"`
	IMDb string `json:"imdb"`
}

func recordedCast(cast []creditedActor) []recordedCredit {
	made := []recordedCredit{}
	for at, actor := range cast {
		if actor.Order != at || actor.Thumb != "" {
			panic("the order of an actor is the place in the list")
		}
		made = append(made, recordedCredit{actor.Name, actor.Role, actor.IDs[contributorIMDbScheme]})
	}
	return made
}

func recordedCrew(people []creditedPerson) []recordedCredit {
	made := []recordedCredit{}
	for _, person := range people {
		made = append(made, recordedCredit{Name: person.Name, IMDb: person.IDs[contributorIMDbScheme]})
	}
	return made
}

func TestTheRecordedPrincipalsAreCurrent(t *testing.T) {
	type answer struct {
		// The rows of title.principals for one title, and the names of name.basics.
		Rows      string            `json:"rows"`
		Names     map[string]string `json:"names"`
		Cast      []recordedCredit  `json:"cast"`
		Directors []recordedCredit  `json:"directors"`
		Writers   []recordedCredit  `json:"writers"`
	}
	names := map[string]string{"nm1": "Nora Vance", "nm2": "Ada Ferris", "nm3": "Ilse Marr", "nm4": ""}
	rows := []string{
		"",
		"tt1\t1\tnm1\tactress\t\\N\t[\"Captain Vance\"]\n",
		"tt1\t1\tnm1\tactress\t\\N\t[\"Keeper\",\"Narrator\"]\ntt1\t2\tnm2\tactor\t\\N\t\\N\n",
		"tt1\t10\tnm1\tactor\t\\N\t[]\ntt1\t9\tnm2\tself\t\\N\t[\"Self\"]\n",
		"tt1\tx\tnm1\tactor\t\\N\t[\" \",\"A\",\"\"]\ntt1\t-1\tnm2\tactor\t\\N\t\"A\"\ntt1\t\\N\tnm3\tactor\t\\N\t[1]\n",
		"tt1\t1\tnm1\tactor\t\\N\t[\"One\"]\ntt1\t2\tnm1\tactor\t\\N\t[\"Two\"]\ntt1\t3\tnm1\tdirector\t\\N\t\\N\ntt1\t4\tnm1\twriter\t\\N\t\\N\ntt1\t5\tnm1\twriter\t\\N\t\\N\n",
		"tt1\t1\tnm4\tactor\t\\N\t\\N\ntt1\t2\tnm9\tdirector\t\\N\t\\N\ntt1\t3\tnm3\tdirector\t\\N\t\\N\n",
		"tt1\t1\tnm1\tproducer\t\\N\t\\N\ntt1\t2\tnm2\tarchive_footage\t\\N\t[\"Self\"]\ntt1\t3\tnm3\tActor\t\\N\t\\N\n",
		"tt1\t2\tnm1\tactor\t\\N\t[\"a \\\"b\\\" \\u00e9\"]\ntt1\t2\tnm2\tactor\t\\N\t[\"A\"] x\ntt1\t2\tnm3\tactor\t\\N\t[null,\"B\"]\n",
		"tt1\t1\tnm1\n tt1\t1\tnm1\tactor\ntt1\t+3\tnm2\tactor\ntt1\t 2\tnm3\tactor\n",
	}
	answers := make([]answer, 0, len(rows))
	for _, text := range rows {
		var held []principal
		err := readDatasetRows(strings.NewReader("header\n"+text), func(cells [][]byte) {
			part := principalParts[datasetCell(cells, 3)]
			if datasetCell(cells, 0) != "tt1" || part == "" {
				return
			}
			ordering, _ := strconv.Atoi(datasetCell(cells, 1))
			held = append(held, principal{ordering: ordering, person: datasetCell(cells, 2), part: part,
				characters: datasetCell(cells, 5)})
		})
		if err != nil {
			t.Fatal(err)
		}
		credits := principalCredits(held, names)
		answers = append(answers, answer{Rows: text, Names: names, Cast: recordedCast(credits.Cast),
			Directors: recordedCrew(credits.Directors), Writers: recordedCrew(credits.Writers)})
	}
	keepRecorded(t, "imdb/principals.json", answers)
}

func TestTheRecordedAlternatesAreCurrent(t *testing.T) {
	type chosen struct {
		Title    string `json:"title"`
		Region   string `json:"region"`
		Language string `json:"language"`
		Original bool   `json:"original"`
	}
	type answer struct {
		Title  string   `json:"title"`
		Rows   string   `json:"rows"`
		Chosen []chosen `json:"chosen"`
	}
	row := func(title, region, language, original string) string {
		return "tt1\t1\t" + title + "\t" + region + "\t" + language + "\t\\N\t\\N\t" + original + "\n"
	}
	many := row("Une", "FR", `\N`, "1")
	for _, name := range []string{"One", "Two", "Three", "Four", "Five", "Six"} {
		many += row(name, "US", `\N`, "0")
	}
	cases := []struct{ title, rows string }{
		{"Winter Harbour", ""},
		{"Winter Harbour", row("Winter Harbour", "US", `\N`, "0") + row("Vinterhamnen", "SE", `\N`, "0") +
			row("Harbour of Winter", "GB", `\N`, "0") + row("Port d'hiver", `\N`, `\N`, "1") +
			row("Winter Harbor", "XWW", "en", "0") + row("WINTER  HARBOUR!", "GB", `\N`, "0")},
		{"Winter Harbour", row("Puerto", "US", "es", "0") + row("Port", "US", "fr", "1") + row("Port", "US", "en", "0")},
		{"The Long Survey", many},
		{"", row("!!", "US", `\N`, "0") + row(" Spaced ", "US", `\N`, "0") + row(`\N`, "US", `\N`, "0")},
		{"İstanbul", row("istanbul", "US", `\N`, "0") + row("ISTANBUL 2", "US", `\N`, "0")},
		{"東京の夜", row("東京の夜", `\N`, "ja", "1") + row("Tokyo Nights", "US", "en", "0")},
		{"हिन्दी", row("हन्द", `\N`, "en", "0") + row("हिन्दी २", `\N`, "en", "0")},
		{"Ⅳ", row("½", `\N`, "en", "0") + row("Ⅳ ²", `\N`, "en", "0") + row("٤", `\N`, "en", "0")},
		{"Short", "tt1\t1\tTwo\ntt1\n" + row("Three", "US", "\\N", "1 ")},
	}
	answers := make([]answer, 0, len(cases))
	for _, one := range cases {
		var rows []akaRow
		err := readDatasetRows(strings.NewReader("header\n"+one.rows), func(cells [][]byte) {
			if aka := akaOf(cells); aka.wanted() {
				rows = append(rows, aka)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		made := answer{Title: one.title, Rows: one.rows, Chosen: []chosen{}}
		for _, held := range chooseAlternates(rows, one.title) {
			made.Chosen = append(made.Chosen, chosen(held))
		}
		answers = append(answers, made)
	}
	keepRecorded(t, "imdb/alternates.json", answers)
}

// The letters and the digits of Go's unicode package, as a table of Rust.
func TestTheRecordedLettersAreCurrent(t *testing.T) {
	var made strings.Builder
	made.WriteString("//! The characters of two categories of Unicode " + unicode.Version + ".\n")
	for _, table := range []struct {
		name, says string
		holds      func(rune) bool
	}{
		{"LETTERS", "The letters, which are the categories Lu, Ll, Lt, Lm, and Lo.", unicode.IsLetter},
		{"DIGITS", "The decimal digits, which are the category Nd.", unicode.IsDigit},
	} {
		var ranges []string
		for character := rune(0); character <= unicode.MaxRune; character++ {
			if !table.holds(character) {
				continue
			}
			first := character
			for table.holds(character + 1) {
				character++
			}
			ranges = append(ranges, fmt.Sprintf("    (0x%X, 0x%X),\n", first, character))
		}
		fmt.Fprintf(&made, "\n/// %s\npub(super) const %s: [(u32, u32); %d] = [\n%s];\n", table.says, table.name,
			len(ranges), strings.Join(ranges, ""))
	}
	path := filepath.Join("programs", "src", "letters", "table.rs")
	if os.Getenv("RECORD") != "" {
		if err := os.WriteFile(path, []byte(made.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	held, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(held) != made.String() {
		t.Errorf("%s is not what this program answers. RECORD=1 writes it again.", path)
	}
}
