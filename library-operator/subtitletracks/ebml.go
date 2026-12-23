package subtitletracks

// EBML is the binary form that Matroska uses (RFC 8794): a tree of elements,
// each with an id, a size, and that many bytes of data.

import (
	"iter"
	"math"
)

// A number with its own length in its first byte. The first set bit says how
// many bytes it has, and an id keeps that bit where a size drops it. The
// length is 0 where the bytes hold no such number.
func variable(data []byte, keepMarker bool) (value uint64, length int) {
	if len(data) == 0 || data[0] == 0 {
		return 0, 0
	}
	length = 1
	for marker := byte(0x80); data[0]&marker == 0; marker >>= 1 {
		length++
	}
	if len(data) < length {
		return 0, 0
	}
	value = uint64(data[0])
	if !keepMarker {
		value &= 1<<(8-length) - 1
	}
	for _, next := range data[1:length] {
		value = value<<8 | uint64(next)
	}
	return value, length
}

// The id and the size of the element at the front of data, and the length of
// the two. An element of unknown size, which a live muxer writes, has the
// largest size there is, so nothing reads it whole.
func elementAt(data []byte) (id, size uint64, header int, held bool) {
	id, idLength := variable(data, true)
	if idLength == 0 || idLength > 4 {
		return 0, 0, 0, false
	}
	size, sizeLength := variable(data[idLength:], false)
	if sizeLength == 0 {
		return 0, 0, 0, false
	}
	if size == 1<<(7*sizeLength)-1 {
		size = math.MaxUint64
	}
	return id, size, idLength + sizeLength, true
}

// The elements in data, by id. It stops at the first one that does not fit,
// so a damaged element ends the list.
func elements(data []byte) iter.Seq2[uint64, []byte] {
	return func(yield func(uint64, []byte) bool) {
		for len(data) > 0 {
			id, size, header, held := elementAt(data)
			if !held || size > uint64(len(data)-header) {
				return
			}
			end := header + int(size)
			if !yield(id, data[header:end]) {
				return
			}
			data = data[end:]
		}
	}
}

// An unsigned number of an element. One longer than 8 bytes is damage, and
// reads as the largest number, which every check refuses.
func number(data []byte) uint64 {
	if len(data) > 8 {
		return math.MaxUint64
	}
	var value uint64
	for _, next := range data {
		value = value<<8 | uint64(next)
	}
	return value
}
