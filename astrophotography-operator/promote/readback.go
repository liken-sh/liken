package promote

import (
	"os"

	"golang.org/x/sys/unix"
)

// readBack returns the SHA-256 of a copy that copyFile has synced. It
// first asks the kernel to drop the file's pages from the page cache.
// Without that, the hash would cover the pages that the copy just
// wrote, and would match whatever the storage holds.
//
// On a local disk, the bytes then come from the disk or its own cache.
// On an NFS or SMB share, they come from the server. A match proves
// that the server returns the frame's bytes. It does not prove that the
// bytes are on the server's disk, because the server can answer from
// its memory.
//
// The advice is best effort. The kernel can keep pages, and a file
// system can refuse the advice. The hash is still worth comparing then,
// because the sync reported no write error, so readBack ignores a
// refusal.
func readBack(name string) (string, error) {
	file, err := os.Open(name)
	if err != nil {
		return "", err
	}
	defer file.Close()
	_ = unix.Fadvise(int(file.Fd()), 0, 0, unix.FADV_DONTNEED)
	sum, _, err := hashOf(file)
	return sum, err
}
