package replica

import (
	"bytes"
	"errors"
	"math"
	"testing"
)

func text(s string) Value     { return Value{Type: Text, Bytes: []byte(s)} }
func integer(n int64) Value   { return Value{Type: Integer, Integer: n} }
func float(f float64) Value   { return Value{Type: Real, Real: f} }
func key(values ...Value) Key { return Key{Table: "plays", Values: values} }

func fullRow() Row {
	return Row{Key: key(text("a"), integer(-7)), Version: Version{
		Stamp: Stamp{At: 1_800_000_000_000, Site: math.MaxInt64, N: 9}, From: 4,
		Past: []Run{{Site: 5, From: 1, Through: 3}, {Site: 6, From: 2, Through: 2}},
		Columns: []Column{
			{Name: "blob", Value: Value{Type: Blob, Bytes: []byte{0, 255}}},
			{Name: "null", Value: Value{}},
			{Name: "real", Value: float(math.Inf(-1))},
			{Name: "text", Value: text("\x00\xff")},
		},
	}}
}

func TestDecodeRowReturnsWhatAppendWrote(t *testing.T) {
	want := fullRow().Append(nil)
	row, rest, err := DecodeRow(append(bytes.Clone(want), "rest"...))
	if err != nil {
		t.Fatal(err)
	}
	if got := row.Append(nil); !bytes.Equal(got, want) || string(rest) != "rest" {
		t.Errorf("got %x and rest %q, want %x", got, rest, want)
	}
}

func TestDecodeRowRefusesEachShorterEncoding(t *testing.T) {
	whole := fullRow().Append(nil)
	for n := range whole {
		if _, _, err := DecodeRow(whole[:n]); !errors.Is(err, ErrEncoding) {
			t.Errorf("the first %d bytes gave the error %v", n, err)
		}
	}
}

func TestDecodeRowRefusesARealThatSQLiteCannotStore(t *testing.T) {
	row := fullRow()
	row.Version.Columns = []Column{{Name: "real", Value: float(math.NaN())}}
	if _, _, err := DecodeRow(row.Append(nil)); !errors.Is(err, ErrEncoding) {
		t.Errorf("got the error %v, want %v", err, ErrEncoding)
	}
}

func TestKeysThatSQLiteFindsEqualHaveOneEncoding(t *testing.T) {
	for _, c := range []struct {
		name string
		a, b Value
		same bool
	}{
		{"an integer and the equal real", integer(1), float(1), true},
		{"zero and negative zero", integer(0), float(math.Copysign(0, -1)), true},
		{"the smallest integer", integer(math.MinInt64), float(math.MinInt64), true},
		{"a real over the integers", integer(math.MaxInt64), float(1 << 63), false},
		{"a fraction", integer(1), float(1.5), false},
		{"a text", integer(1), text("1"), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := bytes.Equal(key(c.a).Append(nil), key(c.b).Append(nil)); got != c.same {
				t.Errorf("same encoding is %v, want %v", got, c.same)
			}
		})
	}
}

func FuzzDecodeRow(f *testing.F) {
	f.Add(fullRow().Append(nil))
	f.Add(Row{Key: key(float(2)), Version: Version{Dead: true}}.Append(nil))
	f.Fuzz(func(t *testing.T, b []byte) {
		row, rest, err := DecodeRow(b)
		if err != nil {
			return
		}
		if got := append(row.Append(nil), rest...); !bytes.Equal(got, b) {
			t.Errorf("%x decodes and encodes as %x", b, got)
		}
	})
}
