package roland

import (
	"encoding/hex"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
)

// The replies are from a JV-2080. Each name is invented and the
// checksum after it is new.
func replies(t *testing.T) map[string][]byte {
	t.Helper()
	data, err := os.ReadFile("testdata/jv-2080.txt")
	if err != nil {
		t.Fatal(err)
	}
	all := make(map[string][]byte)
	for line := range strings.Lines(string(data)) {
		key, encoded, _ := strings.Cut(strings.TrimSpace(line), " ")
		all[key] = packet(t, encoded)
	}
	return all
}

func packet(t *testing.T, encoded string) []byte {
	t.Helper()
	msg, err := hex.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	return msg
}

func expect[T any](t *testing.T, got, want T) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func identified(t *testing.T, r map[string][]byte) *Cache {
	t.Helper()
	c := New(0)
	expect(t, hex.EncodeToString(c.Next()), "f07e7f0601f7")
	expect(t, c.Receive(r["identity"]), Update{Heard: true, Complete: true})
	expect(t, c.State().DeviceID, 17)
	expect(t, hex.EncodeToString(c.Next()), "f041106a1100000000000000621ef7")
	return c
}

// edit builds a front panel announcement or a changed reply.
func edit(address string, data ...byte) []byte {
	encoded, err := hex.DecodeString("f041106a12" + address)
	if err != nil {
		panic(err)
	}
	msg := append(encoded, data...)
	sum := 0
	for _, b := range msg[5:] {
		sum += int(b)
	}
	return append(msg, byte(-sum&127), 0xf7)
}

func systemInPerformance(r map[string][]byte) []byte {
	block := r["system"][9:107]
	block[0] = 0
	return edit("00000000", block...)
}

func readingParts(t *testing.T, r map[string][]byte) *Cache {
	t.Helper()
	c := identified(t, r)
	expect(t, c.Receive(systemInPerformance(r)), Update{Heard: true, Complete: true})
	expect(t, hex.EncodeToString(c.Next()), "f041106a11010000000000000c73f7")
	expect(t, c.Receive(r["performance"]), Update{Heard: true, Complete: true})
	expect(t, hex.EncodeToString(c.Next()), "f041106a110100100000000f1a46f7")
	return c
}

func performance(t *testing.T, r map[string][]byte) *Cache {
	t.Helper()
	c := readingParts(t, r)
	for i := 1; i <= 16; i++ {
		expect(t, c.Receive(r[fmt.Sprintf("part%d", i)]), Update{Heard: true, Complete: i == 16})
	}
	for _, pair := range []struct{ request, name string }{
		{"f041106a11020000000000000c72f7", "name1"},
		{"f041106a11020100000000000c71f7", "name2"},
		{"f041106a11020900000000000c69f7", "name10"},
	} {
		expect(t, hex.EncodeToString(c.Next()), pair.request)
		expect(t, c.Receive(r[pair.name]), Update{Heard: true, Complete: true})
	}
	expect(t, c.Next(), nil)
	return c
}
