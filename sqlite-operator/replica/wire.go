package replica

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// The limits of a message. A copy keeps to them when it sends, so a message
// over a limit is damaged or hostile.
const (
	// MaxMessage is the size of the largest message: a row with 1 MiB of text
	// and blobs, and what is around them.
	MaxMessage = 1<<20 + 64<<10
	// MaxRow is the encoded size of the largest row that can leave a node. A
	// larger one stays in its copy, and an alert names it.
	MaxRow = MaxMessage - 4<<10

	maxItems = 1 << 14 // rows, keys, listed versions, leaves
	maxDays  = 1 << 10
	maxAt    = 1 << 53 // milliseconds; an edit on top must not overflow
)

// ErrProtocol is the cause of the error for a peer with another protocol.
var ErrProtocol = errors.New("the peer uses another protocol")

const (
	kindHello byte = iota + 1
	kindPush
	kindReceipt
	kindAskRoot
	kindTellRoot
	kindAskLeaves
	kindTellLeaves
	kindAskVersions
	kindTellVersions
	kindAskRows
	kindTellRows
	kindAskLost
	kindTellLost
	kindAnnounce
)

func (Hello) kind() byte        { return kindHello }
func (Push) kind() byte         { return kindPush }
func (Receipt) kind() byte      { return kindReceipt }
func (AskRoot) kind() byte      { return kindAskRoot }
func (TellRoot) kind() byte     { return kindTellRoot }
func (AskLeaves) kind() byte    { return kindAskLeaves }
func (TellLeaves) kind() byte   { return kindTellLeaves }
func (AskVersions) kind() byte  { return kindAskVersions }
func (TellVersions) kind() byte { return kindTellVersions }
func (AskRows) kind() byte      { return kindAskRows }
func (TellRows) kind() byte     { return kindTellRows }
func (AskLost) kind() byte      { return kindAskLost }
func (TellLost) kind() byte     { return kindTellLost }
func (Announce) kind() byte     { return kindAnnounce }

// Encode gives the form of a message on the wire.
func (m Message) Encode() []byte {
	b := append(make([]byte, 0, 256), m.Body.kind())
	b = binary.AppendUvarint(b, m.Session)
	b = binary.AppendUvarint(b, m.Number)
	b = binary.AppendVarint(b, m.Site)
	b = binary.AppendUvarint(b, m.Token)
	return m.Body.append(b)
}

func (m Hello) append(b []byte) []byte {
	b = binary.AppendUvarint(b, m.Protocol)
	return binary.AppendVarint(b, m.ForgottenBefore)
}

func (m Push) append(b []byte) []byte {
	b = binary.AppendUvarint(b, m.Chunk)
	b = binary.AppendVarint(b, m.Through)
	b = appendBool(b, m.Waited)
	b = appendRows(b, m.Rows)
	return appendLost(b, m.Lost)
}

func (m Receipt) append(b []byte) []byte {
	b = binary.AppendUvarint(b, m.Chunk)
	b = binary.AppendVarint(b, m.Through)
	b = binary.AppendUvarint(b, uint64(len(m.Results)))
	for _, r := range m.Results {
		b = append(b, byte(r))
	}
	return b
}

func (m Announce) append(b []byte) []byte { return append(append(b, m.Root[:]...), m.Lost[:]...) }

func (m AskRoot) append(b []byte) []byte {
	b = binary.AppendUvarint(b, m.Request)
	return append(b, m.Root[:]...)
}

func (m TellRoot) append(b []byte) []byte {
	b = binary.AppendUvarint(b, m.Request)
	b = appendBool(b, m.Branches != nil)
	if m.Branches != nil {
		b = appendSums(b, m.Branches)
	}
	b = binary.AppendVarint(b, m.LostFrom)
	b = binary.AppendUvarint(b, uint64(len(m.Days)))
	for _, d := range m.Days {
		b = binary.AppendVarint(b, d.Day)
		b = append(b, d.Sum[:]...)
	}
	b = appendBool(b, m.Whole)
	b = binary.AppendUvarint(b, m.Losses)
	return binary.AppendUvarint(b, m.Moves)
}

func (m AskLeaves) append(b []byte) []byte {
	b = binary.AppendUvarint(b, m.Request)
	return appendBytes(b, m.Branches)
}

func (m TellLeaves) append(b []byte) []byte {
	b = binary.AppendUvarint(b, m.Request)
	b = binary.AppendUvarint(b, uint64(len(m.Branches)))
	for _, branch := range m.Branches {
		b = append(b, branch.Branch)
		b = appendSums(b, &branch.Leaves)
	}
	return b
}

func (m AskVersions) append(b []byte) []byte {
	b = binary.AppendUvarint(b, m.Request)
	b = binary.AppendUvarint(b, uint64(len(m.Leaves)))
	for _, l := range m.Leaves {
		b = binary.BigEndian.AppendUint16(b, l)
	}
	return appendBytes(b, m.After)
}

func (m TellVersions) append(b []byte) []byte {
	b = binary.AppendUvarint(b, m.Request)
	b = binary.AppendUvarint(b, uint64(len(m.Leaves)))
	for _, l := range m.Leaves {
		b = binary.BigEndian.AppendUint16(b, l.Leaf)
		b = appendBool(b, l.More)
		b = binary.AppendUvarint(b, uint64(len(l.Listed)))
		for _, r := range l.Listed {
			b = r.append(b)
		}
	}
	return b
}

func (l Listed) append(b []byte) []byte {
	b = l.Key.Append(b)
	b = binary.AppendVarint(b, l.At)
	b = binary.AppendVarint(b, l.Site)
	b = binary.AppendVarint(b, l.N)
	return append(b, l.Sum[:]...)
}

func (m AskRows) append(b []byte) []byte {
	b = binary.AppendUvarint(b, m.Request)
	b = binary.AppendUvarint(b, uint64(len(m.Keys)))
	for _, k := range m.Keys {
		b = k.Append(b)
	}
	return b
}

func (m TellRows) append(b []byte) []byte {
	b = binary.AppendUvarint(b, m.Request)
	b = binary.AppendUvarint(b, uint64(m.Answered))
	return appendRows(b, m.Rows)
}

func (m AskLost) append(b []byte) []byte {
	b = binary.AppendUvarint(b, m.Request)
	b = binary.AppendVarint(b, m.Day)
	return append(b, m.After[:]...)
}

func (m TellLost) append(b []byte) []byte {
	b = binary.AppendUvarint(b, m.Request)
	b = binary.AppendVarint(b, m.Day)
	b = append(b, m.After[:]...)
	b = appendBool(b, m.More)
	return appendLost(b, m.Records)
}

// appendSums writes a bit for each fingerprint and then those that are not
// zero, because most leaves of a small copy are empty.
func appendSums(b []byte, sums *[256]Sum) []byte {
	bits := len(b)
	b = append(b, make([]byte, 32)...)
	for i, s := range sums {
		if s != (Sum{}) {
			b[bits+i/8] |= 1 << (i % 8)
			b = append(b, s[:]...)
		}
	}
	return b
}

func appendBool(b []byte, v bool) []byte {
	if v {
		return append(b, 1)
	}
	return append(b, 0)
}

func appendRows(b []byte, rows []Row) []byte {
	b = binary.AppendUvarint(b, uint64(len(rows)))
	for _, r := range rows {
		b = r.Append(b)
	}
	return b
}

func appendLost(b []byte, records []LostRecord) []byte {
	b = binary.AppendUvarint(b, uint64(len(records)))
	for _, r := range records {
		b = r.Row.Append(b)
		b = binary.AppendVarint(b, r.Day)
		b = appendBytes(b, []byte(r.Reason))
	}
	return b
}

// Decode reads one whole message. It never reserves memory for a length that
// the bytes behind it do not cover.
func Decode(b []byte) (Message, error) {
	if len(b) > MaxMessage {
		return Message{}, fmt.Errorf("decoding a message: %w: %d bytes are more than the limit of %d", ErrEncoding, len(b), MaxMessage)
	}
	d := &decoder{rest: b}
	kind := d.byte()
	m := Message{Session: d.uvarint(), Number: d.uvarint(), Site: d.varint(), Token: d.uvarint()}
	m.Body = d.body(kind)
	if len(d.rest) > 0 {
		d.fail("%d bytes follow the end", len(d.rest))
	}
	if d.err != nil {
		return Message{}, fmt.Errorf("decoding a message of kind %d: %w", kind, d.err)
	}
	return m, nil
}

func (d *decoder) body(kind byte) Body {
	switch kind {
	case kindHello:
		return Hello{Protocol: d.uvarint(), ForgottenBefore: d.varint()}
	case kindPush:
		return Push{Chunk: d.uvarint(), Through: d.varint(), Waited: d.bool(), Rows: d.rows(), Lost: d.lost()}
	case kindReceipt:
		return Receipt{Chunk: d.uvarint(), Through: d.varint(), Results: d.results()}
	case kindAnnounce:
		return Announce{Root: d.sum(), Lost: d.sum()}
	case kindAskRoot:
		return AskRoot{Request: d.uvarint(), Root: d.sum()}
	case kindTellRoot:
		return TellRoot{Request: d.uvarint(), Branches: d.branches(), LostFrom: d.varint(), Days: d.days(), Whole: d.bool(), Losses: d.uvarint(), Moves: d.uvarint()}
	case kindAskLeaves:
		m := AskLeaves{Request: d.uvarint(), Branches: d.bytes()}
		if len(m.Branches) > 256 {
			d.fail("%d branches are more than the 256 of a tree", len(m.Branches))
		}
		return m
	case kindTellLeaves:
		return TellLeaves{Request: d.uvarint(), Branches: d.branchLeaves()}
	case kindAskVersions:
		return AskVersions{Request: d.uvarint(), Leaves: d.leaves(), After: d.bytes()}
	case kindTellVersions:
		return TellVersions{Request: d.uvarint(), Leaves: d.leafVersions()}
	case kindAskRows:
		m := AskRows{Request: d.uvarint()}
		for range d.items(maxItems, "keys") {
			m.Keys = append(m.Keys, d.key())
		}
		return m
	case kindTellRows:
		return TellRows{Request: d.uvarint(), Answered: d.count(maxItems, "answered keys"), Rows: d.rows()}
	case kindAskLost:
		return AskLost{Request: d.uvarint(), Day: d.varint(), After: d.sum()}
	case kindTellLost:
		return TellLost{Request: d.uvarint(), Day: d.varint(), After: d.sum(), More: d.bool(), Records: d.lost()}
	}
	d.fail("%d is not a kind of message", kind)
	return nil
}

// items is the length of a list whose items take a byte or more each, so a
// false length cannot reserve memory.
func (d *decoder) items(limit int, what string) int {
	n := d.count(limit, what)
	if n > len(d.rest) {
		d.fail("%d %s do not fit into the %d bytes that follow", n, what, len(d.rest))
		return 0
	}
	return n
}

func (d *decoder) bool() bool {
	v := d.byte()
	if v > 1 {
		d.fail("%d is not a truth value", v)
	}
	return v == 1
}

func (d *decoder) sum() (s Sum) {
	if len(d.rest) < len(s) {
		d.fail("a checksum has %d of its %d bytes", len(d.rest), len(s))
		return s
	}
	d.rest = d.rest[copy(s[:], d.rest):]
	return s
}

func (d *decoder) uint16() uint16 {
	hi := d.byte()
	return uint16(hi)<<8 | uint16(d.byte())
}

// row accepts a version that no site could have written. The merge refuses it,
// so one bad row does not cost the message or the link.
func (d *decoder) row() Row {
	if d.err != nil {
		return Row{}
	}
	row, rest, err := DecodeRow(d.rest)
	if err != nil {
		d.err = err
		return Row{}
	}
	d.rest = rest
	return row
}

func (d *decoder) rows() (rows []Row) {
	for range d.items(maxItems, "rows") {
		rows = append(rows, d.row())
	}
	return rows
}

func (d *decoder) lost() (records []LostRecord) {
	for range d.items(maxItems, "lost records") {
		records = append(records, LostRecord{Row: d.row(), Day: d.varint(), Reason: string(d.bytes())})
	}
	return records
}

func (d *decoder) results() (results []Result) {
	for range d.items(maxItems, "results") {
		r := Result(d.byte())
		if r < Held || r > Refused {
			d.fail("%d is not a result", r)
		}
		results = append(results, r)
	}
	return results
}

func (d *decoder) branches() *[256]Sum {
	if !d.bool() {
		return nil
	}
	sums := new([256]Sum)
	d.sums(sums)
	return sums
}

func (d *decoder) sums(sums *[256]Sum) {
	if len(d.rest) < 32 {
		d.fail("a list of fingerprints has %d of its 32 first bytes", len(d.rest))
		return
	}
	bits := d.rest[:32]
	d.rest = d.rest[32:]
	for i := range sums {
		if bits[i/8]&(1<<(i%8)) == 0 {
			continue
		}
		if sums[i] = d.sum(); sums[i] == (Sum{}) {
			d.fail("the fingerprint %d is zero and not left out", i)
			return
		}
	}
}

func (d *decoder) days() (days []DaySum) {
	for range d.items(maxDays, "days") {
		days = append(days, DaySum{Day: d.varint(), Sum: d.sum()})
	}
	return days
}

func (d *decoder) branchLeaves() (branches []BranchLeaves) {
	for range d.items(askBranches, "branches") {
		b := BranchLeaves{Branch: d.byte()}
		d.sums(&b.Leaves)
		if d.err != nil {
			return nil
		}
		branches = append(branches, b)
	}
	return branches
}

func (d *decoder) leaves() (leaves []uint16) {
	for range d.items(maxItems, "leaves") {
		leaves = append(leaves, d.uint16())
	}
	return leaves
}

func (d *decoder) leafVersions() (leaves []LeafVersions) {
	for range d.items(maxItems, "leaves") {
		l := LeafVersions{Leaf: d.uint16(), More: d.bool()}
		for range d.items(maxItems, "versions") {
			l.Listed = append(l.Listed, Listed{
				Key:   d.key(),
				Stamp: Stamp{At: d.varint(), Site: d.varint(), N: d.varint()},
				Sum:   d.sum(),
			})
		}
		leaves = append(leaves, l)
	}
	return leaves
}
