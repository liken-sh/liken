package replica

import (
	"bytes"
	"errors"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func filled(n byte) (s Sum) {
	for i := range s {
		s[i] = n
	}
	return s
}

func messages() map[string]Body {
	record := LostRecord{Row: fullRow(), Day: 20_000, Reason: LostToLaterEdit}
	listed := Listed{Key: key(text("a")), Stamp: Stamp{At: 1, Site: 2, N: 3}, Sum: filled(4)}
	sums := [256]Sum{0: filled(1), 9: filled(2), 255: filled(3)}
	return map[string]Body{
		"hello":                  Hello{Protocol: Protocol, ForgottenBefore: 7},
		"push":                   Push{Chunk: 1, Through: 2, Waited: true, Rows: []Row{fullRow()}, Lost: []LostRecord{record}},
		"empty push":             Push{Chunk: 1},
		"receipt":                Receipt{Chunk: 1, Through: 2, Results: []Result{Held, Lost, Refused}},
		"announce":               Announce{Root: filled(1), Lost: filled(2)},
		"ask root":               AskRoot{Request: 1, Root: filled(1)},
		"tell root":              TellRoot{Request: 1, Branches: &sums, LostFrom: 19_970, Days: []DaySum{{Day: 20_000, Sum: filled(5)}}},
		"tell root when equal":   TellRoot{Request: 1, LostFrom: 19_970},
		"ask leaves":             AskLeaves{Request: 1, Branches: []uint8{0, 255}},
		"tell leaves":            TellLeaves{Request: 1, Branches: []BranchLeaves{{Branch: 3, Leaves: sums}}},
		"ask versions":           AskVersions{Request: 1, Leaves: []uint16{0, 65535}, After: []byte("k")},
		"tell versions":          TellVersions{Request: 1, Leaves: []LeafVersions{{Leaf: 65535, More: true, Listed: []Listed{listed}}}},
		"ask rows":               AskRows{Request: 1, Keys: []Key{key(text("a"))}},
		"tell rows":              TellRows{Request: 1, Answered: 2, Rows: []Row{fullRow()}},
		"ask for lost records":   AskLost{Request: 1, Day: 20_000, After: filled(6)},
		"tell some lost records": TellLost{Request: 1, Day: 20_000, After: filled(6), Records: []LostRecord{record}, More: true},
	}
}

func TestDecodeReturnsTheMessageThatWasEncoded(t *testing.T) {
	for name, body := range messages() {
		t.Run(name, func(t *testing.T) {
			want := Message{Session: 1 << 63, Number: 1 << 63, Site: 1<<63 - 1, Token: 5, Body: body}
			got, err := Decode(want.Encode())
			if err != nil {
				t.Fatal(err)
			}
			if again := got.Encode(); !bytes.Equal(again, want.Encode()) || reflect.TypeOf(got.Body) != reflect.TypeOf(body) {
				t.Errorf("got %+v, want %+v", got, want)
			}
		})
	}
}

func TestDecodeRefusesEachShorterMessage(t *testing.T) {
	for name, body := range messages() {
		t.Run(name, func(t *testing.T) {
			whole := Message{Session: 1, Token: 5, Body: body}.Encode()
			for n := range whole {
				if _, err := Decode(whole[:n]); !errors.Is(err, ErrEncoding) {
					t.Fatalf("the first %d of %d bytes: got error %v, want %v", n, len(whole), err, ErrEncoding)
				}
			}
		})
	}
}

func TestDecodeRefusesHostileMessages(t *testing.T) {
	for name, body := range map[string]Body{
		"a result that does not exist":    Receipt{Results: []Result{9}},
		"more branches than a tree has":   AskLeaves{Branches: make([]uint8, 257)},
		"more leaves than one answer has": TellLeaves{Branches: make([]BranchLeaves, askBranches+1)},
		"more results than one push has":  Receipt{Results: bytes16k(Held)},
	} {
		t.Run(name, func(t *testing.T) {
			if m, err := Decode(Message{Body: body}.Encode()); !errors.Is(err, ErrEncoding) {
				t.Errorf("got %+v and error %v, want %v", m, err, ErrEncoding)
			}
		})
	}
}

func bytes16k(r Result) []Result { return []Result(strings.Repeat(string(rune(r)), maxItems+1)) }

func TestDecodeRefusesALargerMessageThanTheLimit(t *testing.T) {
	if _, err := Decode(make([]byte, MaxMessage+1)); !errors.Is(err, ErrEncoding) {
		t.Errorf("got error %v, want %v", err, ErrEncoding)
	}
}

func TestTheLargestRowFitsIntoEachMessageThatHasRows(t *testing.T) {
	r := Row{Key: key(text("a")), Version: Version{Stamp: Stamp{At: 1, Site: 1, N: 1}, From: 1, Columns: []Column{{Name: "blob"}}}}
	r.Version.Columns[0].Value = Value{Type: Blob, Bytes: make([]byte, 1<<20)}
	r.Version.Columns[0].Value.Bytes = make([]byte, MaxRow-(len(r.Append(nil))-1<<20))
	if n := len(r.Append(nil)); n != MaxRow {
		t.Fatalf("the row has %d bytes, want %d", n, MaxRow)
	}
	record := LostRecord{Row: r, Day: 1 << 60, Reason: LostToLaterEdit}
	for name, body := range map[string]Body{
		"push":        Push{Chunk: 1 << 63, Through: 1 << 60, Rows: []Row{r}},
		"lost record": Push{Chunk: 1 << 63, Through: 1 << 60, Lost: []LostRecord{record}},
		"answer":      TellRows{Request: 1 << 63, Answered: 1, Rows: []Row{r}},
		"lost answer": TellLost{Request: 1 << 63, Day: 1 << 60, Records: []LostRecord{record}},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Decode(Message{Session: 1 << 63, Number: 1 << 63, Token: 1 << 63, Body: body}.Encode()); err != nil {
				t.Error(err)
			}
		})
	}
}

// impossibleTruth is a message whose LeafVersions.More has the byte 2.
func impossibleTruth() []byte {
	encode := func(more bool) []byte {
		return Message{Session: 1, Token: 2, Body: TellVersions{Request: 1, Leaves: []LeafVersions{{Leaf: 7, More: more}}}}.Encode()
	}
	b, other := encode(true), encode(false)
	for i := range b {
		if b[i] != other[i] {
			b[i] = 2
		}
	}
	return b
}

func TestAnImpossibleTruthValueIsRefused(t *testing.T) {
	if m, err := Decode(impossibleTruth()); err == nil {
		t.Errorf("got the message %+v, want an error", m)
	}
}

// FuzzDecode checks that no bytes from the network panic, that a message has
// one encoding, and that a short message cannot make a copy reserve much
// memory.
func FuzzDecode(f *testing.F) {
	for _, body := range messages() {
		f.Add(Message{Session: 1, Token: 2, Body: body}.Encode())
	}
	f.Add(impossibleTruth())
	f.Fuzz(func(t *testing.T, b []byte) {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		m, err := Decode(b)
		runtime.ReadMemStats(&after)
		if used, most := after.TotalAlloc-before.TotalAlloc, uint64(512<<10+400*len(b)); used > most {
			t.Errorf("%d bytes made the decoder reserve %d, want at most %d", len(b), used, most)
		}
		if err != nil {
			return
		}
		if again := m.Encode(); !bytes.Equal(again, b) {
			t.Errorf("%x was read as %+v, whose encoding is %x", b, m, again)
		}
	})
}
