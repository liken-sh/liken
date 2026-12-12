package releases

// This file reads a channel's listing: the keys of its objects, and
// the ETag that storage reported for each one, which Index compares
// with the pages it renders (changed.go).
//
// The release workflow pipes `s3cmd ls --recursive --long-listing`
// straight in, so the format here is s3cmd's. subcmd_bucket_list in
// s3cmd prints each object as
//
//	"%(timestamp)16s %(size)s  %(md5)-35s  %(storageclass)-11s  %(uri)s"
//
// with the timestamp as %Y-%m-%d %H:%M, the ETag with its quotes
// stripped, and the URI as s3://<bucket>/<key>. The ETag and the
// storage class can each be blank, which leaves only spaces in their
// columns, so the columns cannot be counted from the right. The key is
// everything after the URI's bucket, which keeps any spaces in it.
//
// --long-listing prints the ETag as storage reported it. --list-md5
// prints the same column, but it replaces the ETag of each object
// uploaded in parts with the MD5 that s3cmd saved in the object's
// metadata, and fetching that costs a request for every such object.
// Every release holds some, liken.sqfs among them, so that cost would
// grow with the channel. The index needs none of those MD5s: no page
// is large enough to be sent in parts, and Index writes a page whose
// ETag has a part count.
//
// Any bucket is accepted. A listing comes from one bucket, and keys
// are relative to it, so a flag naming the bucket would only be a
// second copy of a name the caller already gave s3cmd.

import (
	"bufio"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

// etagPattern matches an ETag as S3 reports it: the hex MD5 of the
// object, followed by a part count when it was uploaded in parts.
var etagPattern = regexp.MustCompile(`^[0-9a-fA-F]{32}(-[0-9]+)?$`)

// ReadListing reads a channel's listing, one object per line, and
// returns the keys and the ETag of each key that had one. A line is
// either a line of `s3cmd ls --recursive --long-listing`, or a bare
// key. A bare key has no ETag, so Index writes every page listed that
// way, and a plain list of keys renders the whole index. So does a
// listing without --long-listing, which has no ETag column. Blank lines,
// and the DIR lines that stand for prefixes in a listing that is not
// recursive, are skipped. A line that has an s3:// URI but does not
// read as s3cmd's format is an error, because guessing at it could
// drop a key or attach the wrong ETag.
func ReadListing(r io.Reader) ([]string, map[string]string, error) {
	var keys []string
	etags := map[string]string{}
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}
		at := strings.Index(line, " s3://")
		if at < 0 {
			keys = append(keys, strings.TrimSpace(line))
			continue
		}
		columns := strings.Fields(line[:at])
		if len(columns) == 1 && columns[0] == "DIR" {
			continue
		}
		key, etag, err := readS3cmdLine(columns, line[at+len(" s3://"):])
		if err != nil {
			return nil, nil, fmt.Errorf("reading the listing line %q: %w", line, err)
		}
		keys = append(keys, key)
		if etag != "" {
			etags[key] = etag
		}
	}
	return keys, etags, scanner.Err()
}

// readS3cmdLine reads the columns before an object's URI, and the URI
// with its s3:// removed. The columns are the date, the time, the
// size, and then the ETag and the storage class when they are not
// blank.
func readS3cmdLine(columns []string, uri string) (key, etag string, err error) {
	if len(columns) < 3 || len(columns) > 5 {
		return "", "", fmt.Errorf("found %d columns before the URI, want 3 to 5: the date, the time, the size, the ETag, and the storage class", len(columns))
	}
	if _, err := time.Parse("2006-01-02 15:04", columns[0]+" "+columns[1]); err != nil {
		return "", "", fmt.Errorf("the timestamp is not in s3cmd's format: %w", err)
	}
	switch {
	case len(columns) >= 4 && etagPattern.MatchString(columns[3]):
		etag = columns[3]
	case len(columns) == 5:
		return "", "", fmt.Errorf("the column %q where the ETag belongs is not an ETag", columns[3])
	}
	_, key, ok := strings.Cut(uri, "/")
	if !ok || key == "" {
		return "", "", fmt.Errorf("the URI s3://%s names no key", uri)
	}
	return key, etag, nil
}
