package store

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
)

// roundOfLog tells the gaps of a power cut from damage. The kernel writes its cache in
// blocks and in any order. So after a cut, a block of a commit that nobody synced can be
// missing before whole commits. It then has what was there before: zeros, or a part of an
// earlier round of the log. Damage changes a block that the disk has written.
//
// A frame has 24 bytes more than a block. So nearly each block has the salts of a frame,
// which say in which round somebody wrote the block.
type roundOfLog struct {
	file  *os.File
	salts []byte
}

// mostRounds is how much older the first salt of a block can be. SQLite adds one to it at
// each round, and takes a random second one.
const mostRounds = 1 << 16

// isPowerCut reports whether a power cut explains every gap of a log before end. One case it
// gets wrong: damage that makes zeros of a whole block.
//
// Three blocks in 515 have no salts, because of the 24 bytes. A gap there is one of a cut
// when the log has another one that surely is. Otherwise unsure is true, and cut is false: it
// can be a power cut or damage.
func isPowerCut(path string, end int64) (cut, unsure bool, err error) {
	f, err := openRegular(path, os.O_RDONLY)
	if err != nil {
		return false, false, err
	}
	defer f.Close()
	log := bufio.NewReaderSize(io.NewSectionReader(f, 0, end), 1<<20)
	header, frame := make([]byte, walHeader-frameHeader), make([]byte, frameSize)
	if _, err := io.ReadFull(log, header); err != nil {
		return false, false, nil // The disk does not give a block, which is damage.
	}
	sum := logSum{}
	if sum.add(header[:24]); !sum.is(header[24:]) {
		return false, false, nil // SQLite syncs the header before any frame.
	}
	round := roundOfLog{f, header[16:24]}
	gap := false // Nothing proves the first frame after one.
	sure, doubtful := false, false
	for number := int64(0); ; number++ {
		if _, err := io.ReadFull(log, frame); errors.Is(err, io.EOF) {
			return sure || !doubtful, !sure && doubtful, nil
		} else if err != nil {
			return false, false, nil
		}
		sum.frame(frame)
		present := bytes.Equal(frame[8:16], round.salts)
		right := present && (gap || sum.is(frame[16:]))
		if !right {
			lacks, known := round.lacksPartOf(number, present)
			if !lacks && known {
				return false, false, nil
			}
			sure, doubtful = sure || lacks, doubtful || !lacks
		}
		gap, sum = !right, sumAt(frame[16:])
	}
}

// lacksPartOf reports whether a block of a frame was never written. When the salts are
// wrong, it has to be the one that has them. known is whether each block could tell.
func (r roundOfLog) lacksPartOf(number int64, present bool) (lacks, known bool) {
	first, last := frameAt(number)/blockSize, (frameAt(number+1)-1)/blockSize
	if !present {
		first = (frameAt(number) + 8) / blockSize
		last = first
	}
	known = true
	for block := first; block <= last; block++ {
		one, tells := r.lacks(block)
		lacks, known = lacks || one, known && tells
	}
	return lacks, known
}

func (r roundOfLog) lacks(block int64) (lacks, known bool) {
	data := make([]byte, blockSize)
	n, err := r.file.ReadAt(data, block*blockSize)
	if err != nil && !errors.Is(err, io.EOF) {
		return false, true
	}
	data = data[:n]
	// The first salts that begin in this block. Both are whole in it, or not there.
	at := (block*blockSize - frameAt(0) - 8 + frameSize - 1) / frameSize * frameSize
	if at += frameAt(0) + 8 - block*blockSize; at+8 > int64(n) {
		return isZero(data), isZero(data) || n < blockSize
	}
	// The rest of the block need not be zeros. SQLite writes a header after its contents, and
	// the kernel can write the block before either.
	if isZero(data[max(0, at-8):min(int64(n), at+16)]) {
		return true, true
	}
	older := binary.BigEndian.Uint32(r.salts) - binary.BigEndian.Uint32(data[at:])
	return 0 < older && older <= mostRounds && !bytes.Equal(data[at+4:at+8], r.salts[4:]), true
}

func isZero(p []byte) bool { return bytes.Count(p, []byte{0}) == len(p) }
