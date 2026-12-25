package store

import "sync/atomic"

var failIO atomic.Pointer[func(op, path string, at int64) bool]

// FailIO is for tests. Until somebody calls end, each read, write, and sync for
// which fail returns true gives an error of the disk. That is so for the files of
// every copy that is opened after the call, their logs, what SetAside copies, and
// what Salvage reads. op is "read", "write", or "sync". at is the start of a block of
// 4096 bytes, and 0 for a sync. A read or write of many blocks asks for each of
// them, up to the first that fails. A truncation is a write at its new size.
//
// The shared memory of the log, the directories, and the file of Recorded are not
// in it.
func FailIO(fail func(op, path string, at int64) bool) (end func()) {
	failIO.Store(&fail)
	return func() { failIO.Store(nil) }
}

// firstFault gives the block that fails.
func firstFault(op, path string, at, size int64) (block int64, failed bool) {
	fail := failIO.Load()
	if fail == nil {
		return 0, false
	}
	for block := at - at%blockSize; block < at+size; block += blockSize {
		if (*fail)(op, path, block) {
			return block, true
		}
	}
	return 0, false
}

var failReadahead atomic.Pointer[func(path string, at int64) bool]

// FailReadahead is for tests. The kernel reads a file in blocks of up to 2 MiB, and
// one bad sector then fails the read of all of them. While fail returns true for
// such a block, which starts at the offset at, the first read of anything in it
// gives an error of the disk. The store then reads page by page, and only FailIO can
// fail that. It is for the same files as FailIO.
func FailReadahead(fail func(path string, at int64) bool) (end func()) {
	failReadahead.Store(&fail)
	return func() { failReadahead.Store(nil) }
}

func aheadFails(path string, at, size int64) bool {
	fail := failReadahead.Load()
	if fail == nil {
		return false
	}
	for block := at - at%readahead; block < at+size; block += readahead {
		if (*fail)(path, block) {
			return true
		}
	}
	return false
}
