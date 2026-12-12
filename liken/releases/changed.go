package releases

// This file decides which of the rendered files an index run writes.
//
// Index renders every page on every run and writes only the files
// whose bytes differ from the object the channel already serves. The
// comparison is on the output, not on the inputs. A page depends on
// the templates, the brand stylesheet inlined into it, Go code such
// as Tag and bareTagsFrom, which release the channel document marks
// latest, the notes beside each release, and whether the source
// mirror has anything in it. A list of those inputs would have to
// grow with every change to a template or to the code, and an input
// it missed would leave old pages stale. Comparing the bytes catches
// every input, including ones added later, because each of them can
// only reach a reader through the bytes. Rendering every page is
// cheap next to uploading it, so this costs little.
//
// The same comparison keeps reruns useful. A run that failed partway
// through its upload leaves some objects stale, and the next run
// writes exactly those again. A page someone damaged by hand differs
// from its render, so the next run repairs it too.

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// changedFiles writes rendered files under outDir, skipping each one
// whose bytes match the ETag the channel's listing reported for its
// key. It counts the files that matched, the files whose listed MD5
// differed, and the files it had no MD5 to compare with.
type changedFiles struct {
	outDir     string
	etags      map[string]string
	matched    int
	differed   int
	uncompared int
}

// write writes content to key under the output directory unless the
// listing shows the channel already serves those bytes.
func (c *changedFiles) write(key string, content []byte) error {
	switch etag := c.etags[key]; {
	case !isMD5(etag):
		c.uncompared++
	case servesBytes(etag, content):
		c.matched++
		return nil
	default:
		c.differed++
	}
	path := filepath.Join(c.outDir, filepath.FromSlash(key))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, content, 0o644)
}

// summary says what the run compared and what it wrote.
func (c *changedFiles) summary() string {
	return fmt.Sprintf("%d files rendered: %d match the channel, %d %s, and %d %s no MD5 in the listing to compare; %d written",
		c.matched+c.differed+c.uncompared, c.matched,
		c.differed, plural(c.differed, "differs", "differ"),
		c.uncompared, plural(c.uncompared, "has", "have"),
		c.differed+c.uncompared)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// isMD5 reports whether a listed ETag can be compared with a file's
// MD5. S3 gives an object uploaded in one part an ETag that is the hex
// MD5 of its bytes. An object uploaded in parts gets an ETag with a -N
// suffix that is not the MD5 of anything we can compute here, and an
// empty ETag says nothing at all. A file with either is written, and
// the next listing reports a plain MD5 for it. Every page is far
// smaller than the size at which s3cmd starts sending parts, so this
// costs one extra upload at most.
func isMD5(etag string) bool {
	_, err := hex.DecodeString(etag)
	return len(etag) == 2*md5.Size && err == nil
}

// servesBytes reports whether an object with the listed ETag holds
// content.
//
// An ETag describes the bytes and nothing else. A page whose bytes
// match is not written again, and so not uploaded again, even when the
// object's Content-Type or its ACL is wrong. A change to the MIME type
// that publish.sh sets for a kind of file, or an object that lost its
// public-read ACL, is corrected only when the page's bytes change too,
// or when a run is given bare keys, which writes every page.
func servesBytes(etag string, content []byte) bool {
	sum := md5.Sum(content)
	return strings.EqualFold(etag, hex.EncodeToString(sum[:]))
}
