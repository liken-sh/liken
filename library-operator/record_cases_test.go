package main

// What the record_ tests of the probe, the dialogue, and the marks prove: the
// answers in programs/testdata are those of this program. The program in
// programs/ has to give the same ones, and its own tests read the files.
//
// RECORD=1 writes the files. RECORD_INTO names another directory for them,
// and RECORD_CASES how many generated cases each file then has, for a
// comparison of more cases than the repository keeps.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// The generated cases of one file: as many as the repository keeps, or as
// many as RECORD_CASES asks for.
func generatedCases(kept int) int {
	if more, err := strconv.Atoi(os.Getenv("RECORD_CASES")); err == nil {
		return more
	}
	return kept
}

// Random numbers that are the same in each run. RECORD_SEED is a text of up
// to 8 letters for other ones.
func recordedRandom(name string) *rand.Rand {
	var seed [32]byte
	copy(seed[:24], name)
	copy(seed[24:], os.Getenv("RECORD_SEED"))
	return rand.New(rand.NewChaCha8(seed))
}

// keepCases compares a list of cases with its file under programs/testdata,
// one case to a line, or writes the file.
func keepCases[T any](t *testing.T, name string, cases []T) {
	t.Helper()
	var made bytes.Buffer
	for _, one := range cases {
		line := json.NewEncoder(&made)
		line.SetEscapeHTML(false)
		if err := line.Encode(one); err != nil {
			t.Fatal(err)
		}
	}
	keepFile(t, name, made.Bytes())
}

func keepFile(t *testing.T, name string, made []byte) {
	t.Helper()
	if into := os.Getenv("RECORD_INTO"); into != "" {
		writeFile(t, filepath.Join(into, filepath.Base(name)), string(made))
		return
	}
	path := filepath.Join("programs", "testdata", filepath.FromSlash(name))
	if os.Getenv("RECORD") != "" {
		writeFile(t, path, string(made))
	}
	held, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(held, made) {
		t.Errorf("%s is not what this program answers. RECORD=1 writes it again.", path)
	}
}

// The lines of a file of cases, for a generator that starts from them.
func recordedLines(t *testing.T, name string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("programs", "testdata", filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for scan := bufio.NewScanner(bytes.NewReader(data)); scan.Scan(); {
		lines = append(lines, scan.Text())
	}
	return lines
}

func oneOf[T any](random *rand.Rand, list ...T) T { return list[random.IntN(len(list))] }

// damaged changes a few bytes of some data, takes some out, puts some in, or
// cuts the end off.
func damaged(random *rand.Rand, data []byte) []byte {
	out := bytes.Clone(data)
	for range 1 + random.IntN(4) {
		if len(out) == 0 {
			return out
		}
		at := random.IntN(len(out))
		switch random.IntN(6) {
		case 0:
			out = out[:at]
		case 1:
			out = append(out[:at], out[min(len(out), at+1+random.IntN(8)):]...)
		case 2:
			more := bytes.Clone(out[at:min(len(out), at+1+random.IntN(40))])
			out = append(out[:at], append(more, out[at:]...)...)
		default:
			out[at] = oneOf(random, 0, 1, 0x7f, 0x80, 0xff, byte(random.IntN(256)), out[at]^1, out[at]^0x80)
		}
	}
	return out
}
