package store

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"slices"
)

// follow adds the frames since the last call to the kept log. Call it with the write
// lock of SQLite.
//
// A log whose frames are all in the database starts again with new salts. The copy
// of the old one stays, because it can have a page that is damaged in the database.
// The new frames go after it, with the salts and the checksums of the kept log.
func (a *Aside) follow() error {
	if a.kept == nil && !a.examined {
		return nil // The caller wants no copy.
	}
	if err := a.inPlace(); err != nil {
		return err
	}
	now, err := a.logEnd()
	// SQLite can start the log again for this very transaction. Then nothing was in
	// it that is not in the database.
	if err != nil || now.frames == 0 || now == a.from {
		return err
	}
	if a.examined {
		return fmt.Errorf("%w: a program committed", ErrChangedSince)
	}
	f, err := openRegular(a.files.path()+"-wal", os.O_RDONLY)
	if err != nil {
		return err
	}
	defer f.Close()
	log, kept, to := keptFile{f}, keptFile{a.kept}, a.to
	header := make([]byte, walHeader-frameHeader)
	if _, err := log.ReadAt(header, 0); err != nil {
		return err
	}
	at := a.from
	if at.frames == 0 || at.salts != now.salts {
		at = logEnd{salts: now.salts, sum: sumAt(header[24:])}
	}
	if !bytes.Equal(header[16:24], now.salts[:]) || at.frames > now.frames || binary.BigEndian.Uint32(header) != littleEndianLog {
		return fmt.Errorf("%w: the log has another header", ErrChangedSince)
	}
	page, ok := pageSizeOfLog(header)
	if !ok {
		return fmt.Errorf("%w: the header of the log is damaged", ErrChangedSince)
	}
	frameAt, frameSize := page.frameAt, page.frame()
	if to.frames == 0 {
		if _, err := kept.WriteAt(header, 0); err != nil {
			return err
		}
		to = logEnd{salts: now.salts, sum: sumAt(header[24:])}
	}
	size := frameAt(to.frames)
	if a.broken {
		// What is after the damage can have an edit that is nowhere else.
		if size, err = moveEnd(a.kept, size, (now.frames-at.frames)*frameSize); err != nil {
			return err
		}
	}
	frames := make([]byte, 64*frameSize)
	for at.frames < now.frames {
		some := frames[:min(int64(len(frames)), (now.frames-at.frames)*frameSize)]
		if _, err := log.ReadAt(some, frameAt(at.frames)); err != nil {
			return err
		}
		place := frameAt(to.frames)
		for frame := range slices.Chunk(some, int(frameSize)) {
			if at.sum.frame(frame); !at.sum.is(frame[16:]) {
				return fmt.Errorf("%w: frame %d of the log is damaged", ErrChangedSince, at.frames+1)
			}
			copy(frame[8:], to.salts[:])
			to.sum.frame(frame)
			to.sum.put(frame[16:])
			at.frames++
			to.frames++
		}
		if _, err := kept.WriteAt(some, place); err != nil {
			return err
		}
	}
	size = max(size, frameAt(to.frames))
	if a.broken {
		// The new frames can have another header than those that showed the damage. A
		// log that ends within a frame is a damaged one too.
		mark := []byte("the log was damaged")
		if (size+int64(len(mark))-frameAt(0))%frameSize == 0 {
			mark = append(mark, '.')
		}
		if _, err := kept.WriteAt(mark, size); err != nil {
			return err
		}
		size += int64(len(mark))
	}
	if err := kept.Truncate(size); err != nil {
		return err
	}
	a.from, a.to = at, to
	return kept.Sync()
}

// moveEnd moves everything from one place to the end of the file, and says how large
// the file is then. It begins at the end, so it never writes over what it has to read.
func moveEnd(f *os.File, from, by int64) (size int64, err error) {
	info, err := f.Stat()
	if err != nil || info.Size() <= from {
		return from, err
	}
	some := make([]byte, 1<<20)
	for end := info.Size(); end > from; {
		part := some[:min(int64(len(some)), end-from)]
		end -= int64(len(part))
		if _, err := f.ReadAt(part, end); err != nil {
			return 0, err
		}
		if _, err := f.WriteAt(part, end+by); err != nil {
			return 0, err
		}
	}
	return info.Size() + by, nil
}
