package replica

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

// ErrEncoding is the cause of every error of DecodeRow and DecodeKey.
var ErrEncoding = errors.New("invalid encoding")

// maxKeyValues and maxColumns are over the limit of SQLite, which allows
// 2,000 columns in a table unless it is built with another limit.
const (
	maxKeyValues = 2000
	maxColumns   = 2000
)

// DecodeRow reads the row at the start of b, and returns the bytes after it.
// The row owns its bytes. It accepts only what Append writes, so the row that
// it returns has the same encoding and the same checksum.
func DecodeRow(b []byte) (Row, []byte, error) {
	d := decoder{rest: b}
	row := Row{Key: d.key()}
	v := &row.Version
	v.At, v.Site, v.N, v.From = d.varint(), d.varint(), d.varint(), d.varint()
	for range d.count(MaxPast, "earlier runs") {
		v.Past = append(v.Past, Run{Site: d.varint(), From: d.varint(), Through: d.varint()})
	}
	switch dead := d.byte(); dead {
	case 0, 1:
		v.Dead = dead == 1
	default:
		d.fail("%d is not a valid mark of a deleted row", dead)
	}
	for range d.count(maxColumns, "columns") {
		c := Column{Name: string(d.bytes()), Value: d.value()}
		if n := len(v.Columns); n > 0 && v.Columns[n-1].Name >= c.Name {
			d.fail("column %q is not in order", c.Name)
		}
		v.Columns = append(v.Columns, c)
	}
	if v.Dead && len(v.Columns) > 0 {
		d.fail("a deleted row has %d columns", len(v.Columns))
	}
	if d.err != nil {
		return Row{}, nil, fmt.Errorf("decoding a row: %w", d.err)
	}
	return row, d.rest, nil
}

// DecodeKey reads the key at the start of b, and returns the bytes after it.
func DecodeKey(b []byte) (Key, []byte, error) {
	d := decoder{rest: b}
	key := d.key()
	if d.err != nil {
		return Key{}, nil, fmt.Errorf("decoding a key: %w", d.err)
	}
	return key, d.rest, nil
}

// decoder reads values until the first error. After that, each read answers
// zero, so a caller checks err once.
type decoder struct {
	rest []byte
	err  error
}

func (d *decoder) fail(format string, args ...any) {
	if d.err == nil {
		d.err = fmt.Errorf("%w: "+format, append([]any{ErrEncoding}, args...)...)
	}
	d.rest = nil
}

func (d *decoder) key() Key {
	k := Key{Table: string(d.bytes())}
	for range d.count(maxKeyValues, "key values") {
		v := d.value()
		if v.asKey().Type != v.Type {
			d.fail("the real %v in a key is not written as an integer", v.Real)
		}
		k.Values = append(k.Values, v)
	}
	return k
}

func (d *decoder) value() Value {
	switch t := Type(d.byte()); t {
	case Null:
		return Value{}
	case Integer:
		return Value{Type: t, Integer: d.varint()}
	case Real:
		if len(d.rest) < 8 {
			d.fail("a real has %d of its 8 bytes", len(d.rest))
			return Value{}
		}
		bits := binary.BigEndian.Uint64(d.rest)
		d.rest = d.rest[8:]
		if bits == 1<<63 {
			d.fail("a zero is written as a negative zero")
		}
		f := math.Float64frombits(bits)
		if math.IsNaN(f) {
			// SQLite stores it as a null, so the row would have another checksum.
			d.fail("a real is not a number")
		}
		return Value{Type: t, Real: f}
	case Text, Blob:
		return Value{Type: t, Bytes: d.bytes()}
	default:
		d.fail("%d is not a type of value", t)
		return Value{}
	}
}

func (d *decoder) byte() byte {
	if len(d.rest) == 0 {
		d.fail("the encoding ends early")
		return 0
	}
	b := d.rest[0]
	d.rest = d.rest[1:]
	return b
}

// bytes checks the length against what is there before it allocates.
func (d *decoder) bytes() []byte {
	n := d.uvarint()
	if n > uint64(len(d.rest)) {
		d.fail("a length of %d is more than the %d bytes that follow", n, len(d.rest))
		return nil
	}
	out := append([]byte{}, d.rest[:n]...)
	d.rest = d.rest[n:]
	return out
}

func (d *decoder) count(limit int, what string) int {
	n := d.uvarint()
	if n > uint64(limit) {
		d.fail("%d %s are more than the limit of %d", n, what, limit)
		return 0
	}
	return int(n)
}

func (d *decoder) uvarint() uint64 {
	v, n := binary.Uvarint(d.rest)
	if n <= 0 || n > 1 && d.rest[n-1] == 0 {
		d.fail("a number is cut off, too large, or longer than it needs to be")
		return 0
	}
	d.rest = d.rest[n:]
	return v
}

func (d *decoder) varint() int64 {
	u := d.uvarint()
	v := int64(u >> 1)
	if u&1 != 0 {
		v = ^v
	}
	return v
}
