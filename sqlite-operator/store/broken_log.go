package store

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
)

// brokenLog says how far SQLite reads the log of a damaged database. The document
// "WAL-mode File Format" of SQLite describes the file. Each frame has a checksum
// over itself and all frames before it, so SQLite stops at the first damaged one.
//
// A checkpoint can have moved pages from after that place into the database. The
// tables then have pages of several commits, and the older ones in the log hide
// newer ones in the database.
type brokenLog struct {
	// unread is whether something of the present log is after the place where
	// SQLite stops, or its header is damaged and SQLite reads nothing of it.
	unread bool
	// pages has the place in the log of each page that SQLite reads there.
	pages map[int64]int64
	// later also has the whole frames after the damaged ones.
	later map[int64]int64

	path string
	page pageSize
	// end is where the last commit ends that SQLite reads. hidden is how many ends of a
	// commit come later, and hiddenWhole is how many of those commits lack no frame.
	end                 int64
	hidden, hiddenWhole int
	hiddenEnd           int64 // where the last one of them ends
	// anotherLine is whether the frames after the last commit are what it left of longer
	// commits that were there before. See isLeftover.
	anotherLine bool
	// stoppedByDisk is whether the disk did not give the place where SQLite stops.
	stoppedByDisk bool
}

// readLog takes a block that the disk does not give for a damaged one.
//
// After a damaged frame it goes on. The checksum in a frame is over all frames before
// it, so with the one of its neighbor it proves the frame. The first frame after a
// damaged one has no such neighbor, and does not count.
func readLog(dir string, failed *unread) (found brokenLog, err error) {
	return readLogFile(filepath.Join(dir, FileName+"-wal"), pageSizeIn(dir), -1, failed)
}

// readLogFile reads the log as SQLite does when it starts. When known is not negative,
// somebody has the file open, and SQLite shows that many frames, damaged ones too.
//
// page is the size of the pages of the database, which counts when the header of the log is damaged.
func readLogFile(path string, page pageSize, known int64, failed *unread) (found brokenLog, err error) {
	if size, ok := pageSizeOfLog(headerOf(path, walHeader-frameHeader)); ok {
		page = size
	}
	frameAt := page.frameAt
	found = brokenLog{pages: map[int64]int64{}, later: map[int64]int64{}, path: path, page: page, end: max(0, frameAt(known))}
	if known < 0 {
		found.end = 0
	}
	f, err := openRegular(path, os.O_RDONLY)
	if errors.Is(err, os.ErrNotExist) {
		return found, nil
	}
	if err != nil {
		return found, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return found, err
	}
	log := bufio.NewReaderSize(io.NewSectionReader(blocksOf{keptFile{f}, info.Size(), failed}, 0, info.Size()), 1<<20)
	header, frame := make([]byte, walHeader-frameHeader), make([]byte, page.frame())
	_, err = io.ReadFull(log, header)
	if errors.Is(err, io.EOF) {
		return found, nil
	}
	if err != nil {
		found.unread = true
		return found, nil
	}
	var sum logSum
	sum.add(header[:24])
	salts := bytes.Clone(header[16:24]) // An earlier log has other ones.
	stopped, before := false, make([]byte, frameHeader)
	if binary.BigEndian.Uint32(header) != littleEndianLog || int64(binary.BigEndian.Uint32(header[8:])) != int64(page) || !sum.is(header[24:]) {
		found.unread, stopped, salts = true, true, nil
		found.stoppedByDisk = bytes.Equal(header, unreadableBlock[:len(header)])
	}
	leftover := false
	pending, lacks := map[int64]int64{}, false
	for number := int64(0); ; number++ {
		_, err := io.ReadFull(log, frame)
		if errors.Is(err, io.EOF) {
			return found, nil
		}
		if err != nil {
			found.unread = true
			return found, nil
		}
		if stopped {
			sum = sumAt(before[16:])
		}
		fits := sum
		sum.frame(frame)
		whole := sum.is(frame[16:])
		if salts == nil && whole && bytes.Equal(before[8:16], frame[8:16]) && binary.BigEndian.Uint32(frame) != 0 {
			// The header is damaged. Zeros fit each other too, but no page has the number 0.
			salts = bytes.Clone(frame[8:16])
		}
		present := salts != nil && bytes.Equal(frame[8:16], salts)
		copy(before, frame)
		whole = whole && present
		noBlock := bytes.Contains(frame, unreadableBlock[:32])
		found.stoppedByDisk = found.stoppedByDisk || !stopped && noBlock
		if first := !stopped && !whole && found.end == frameAt(number); first {
			// A power cut can lose the contents of a frame and spare its header.
			leftover = known < 0 && present && !noBlock && isLeftover(fits, frame)
			if leftover {
				lost, _ := roundOfLog{f, salts, page}.lacksPartOf(number, true)
				leftover = !lost
			}
		} else if leftover {
			found.anotherLine, leftover = whole, false
		}
		stopped = stopped || !whole
		found.unread = found.unread || stopped && present || noBlock
		if !whole {
			// A damaged frame can still say that its commit ends there.
			lacks = !present || binary.BigEndian.Uint32(frame[4:]) == 0
			continue
		}
		pending[int64(binary.BigEndian.Uint32(frame))] = frameAt(number) + frameHeader
		if binary.BigEndian.Uint32(frame[4:]) == 0 {
			continue // It is not the last frame of a commit.
		}
		maps.Copy(found.later, pending)
		switch {
		case !stopped:
			maps.Copy(found.pages, pending)
			if known < 0 {
				found.end = frameAt(number + 1)
			}
		case number < known:
			maps.Copy(found.pages, pending)
		default:
			found.hiddenEnd = frameAt(number + 1)
			if found.hidden++; !lacks {
				found.hiddenWhole++
			}
		}
		lacks = false
		clear(pending)
	}
}

// blocksOf gives the text of SetAside for each block that the disk does not give.
type blocksOf struct {
	file   keptFile
	size   int64
	failed *unread
}

func (b blocksOf) ReadAt(p []byte, at int64) (n int, err error) {
	for n < len(p) && at+int64(n) < b.size {
		var m int
		m, err = b.file.ReadAt(p[n:], at+int64(n))
		n += m
		if !diskFailed(err) {
			return n, err
		}
		b.failed.disk(err)
		n += copy(p[n:], unreadableBlock[(at+int64(n))%blockSize:])
		err = nil
	}
	return n, err
}

// littleEndianLog is the first number of a log from a machine that liken runs on.
const littleEndianLog = 0x377f0682

var errBrokenLog = errors.New("a part of the log is damaged, so only rows with a checksum are taken")

// logSum is the checksum of the log.
type logSum struct{ a, b uint32 }

func (s *logSum) add(p []byte) {
	for ; len(p) >= 8; p = p[8:] {
		s.a += binary.LittleEndian.Uint32(p) + s.b
		s.b += binary.LittleEndian.Uint32(p[4:]) + s.a
	}
}

func (s *logSum) is(p []byte) bool {
	return s.a == binary.BigEndian.Uint32(p) && s.b == binary.BigEndian.Uint32(p[4:])
}

// frame adds a frame, whose salts are not in the sum.
func (s *logSum) frame(p []byte) {
	s.add(p[:8])
	s.add(p[frameHeader:])
}

func (s *logSum) put(p []byte) {
	binary.BigEndian.PutUint32(p, s.a)
	binary.BigEndian.PutUint32(p[4:], s.b)
}

func sumAt(p []byte) logSum {
	return logSum{binary.BigEndian.Uint32(p), binary.BigEndian.Uint32(p[4:])}
}

// isLeftover is whether a frame that does not fit the commit before it would not fit with
// one other word either. A large commit can be in the log although SQLite never showed it,
// because its process was killed during the sync. The next commit then goes over its first
// frames. The one after that is not damaged, and proves its neighbor. More damage than one
// word, inside a frame that the disk gives and whose header is whole, looks the same.
func isLeftover(before logSum, frame []byte) bool {
	with := before
	with.frame(frame)
	a, b := binary.BigEndian.Uint32(frame[16:])-with.a, binary.BigEndian.Uint32(frame[20:])-with.b
	// The sum is linear. A change of the word that is n words before the end changes the
	// two numbers by that times two neighbors in the sequence of Fibonacci.
	x, y := uint32(0), uint32(1)
	for range (8 + len(frame) - frameHeader) / 4 {
		// One of the two is odd, and has an inverse.
		var by uint32
		if y%2 == 1 {
			by = b * inverse(y)
		} else {
			by = a * inverse(x)
		}
		if by*x == a && by*y == b {
			return false
		}
		x, y = y, x+y
	}
	return true
}

// inverse is for an odd number. Each round doubles the bits that are right.
func inverse(n uint32) uint32 {
	x := n
	for range 5 {
		x *= 2 - n*x
	}
	return x
}
