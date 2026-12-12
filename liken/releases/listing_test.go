package releases

// Tests for reading a channel's listing. The fixture lines are built
// with the format string that s3cmd's subcmd_bucket_list uses for
// `s3cmd ls --long-listing`, so each one is a line s3cmd would print.

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// s3cmdLine prints one object the way `s3cmd ls --long-listing` does:
// "%(timestamp)16s %(size)s  %(md5)-35s  %(storageclass)-11s  %(uri)s",
// with the size right-aligned in 12 columns.
func s3cmdLine(size, etag, class, uri string) string {
	return fmt.Sprintf("%16s %12s  %-35s  %-11s  %s", "2026-12-11 14:02", size, etag, class, uri)
}

const pageMD5 = "0123456789abcdef0123456789abcdef"

func TestReadListingFindsEachKeyAndItsETag(t *testing.T) {
	cases := []struct {
		name string
		line string
		key  string
		etag string
	}{
		{
			name: "an object uploaded in one part",
			line: s3cmdLine("1234", pageMD5, "STANDARD", "s3://releases.liken.sh/index.html"),
			key:  "index.html",
			etag: pageMD5,
		},
		{
			name: "an object uploaded in parts",
			line: s3cmdLine("448000000", pageMD5+"-30", "STANDARD", "s3://releases.liken.sh/2026.12.11-001/liken.sqfs"),
			key:  "2026.12.11-001/liken.sqfs",
			etag: pageMD5 + "-30",
		},
		{
			name: "an ETag in uppercase",
			line: s3cmdLine("1234", strings.ToUpper(pageMD5), "STANDARD", "s3://releases.liken.sh/index.html"),
			key:  "index.html",
			etag: strings.ToUpper(pageMD5),
		},
		{
			name: "a blank storage class",
			line: s3cmdLine("1234", pageMD5, "", "s3://releases.liken.sh/versions.yaml"),
			key:  "versions.yaml",
			etag: pageMD5,
		},
		{
			name: "a blank ETag",
			line: s3cmdLine("1234", "", "STANDARD", "s3://releases.liken.sh/2026.12.11-001/index.html"),
			key:  "2026.12.11-001/index.html",
		},
		{
			name: "a blank ETag and storage class",
			line: s3cmdLine("1234", "", "", "s3://releases.liken.sh/2026.12.11-001/index.html"),
			key:  "2026.12.11-001/index.html",
		},
		{
			name: "a key with spaces",
			line: s3cmdLine("99", pageMD5, "STANDARD", "s3://releases.liken.sh/sources/kernel/7.1.2/a file  name.tar.xz"),
			key:  "sources/kernel/7.1.2/a file  name.tar.xz",
			etag: pageMD5,
		},
		{
			// s3cmd prints DIROBJ in the size column for a key that
			// ends in a slash.
			name: "a directory object",
			line: s3cmdLine("DIROBJ", pageMD5, "STANDARD", "s3://releases.liken.sh/sources/"),
			key:  "sources/",
			etag: pageMD5,
		},
		{
			// Without --long-listing, s3cmd prints
			// "%(timestamp)16s %(size)s  %(uri)s", and so no ETag.
			name: "a listing that is not long",
			line: fmt.Sprintf("%16s %12s  %s", "2026-12-11 14:02", "1234", "s3://releases.liken.sh/index.html"),
			key:  "index.html",
		},
		{
			name: "a bare key",
			line: "2026.12.11-001/release.yaml",
			key:  "2026.12.11-001/release.yaml",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			keys, etags, err := ReadListing(strings.NewReader(c.line + "\n"))
			if err != nil {
				t.Fatalf("reading %q: %v", c.line, err)
			}
			if !slices.Equal(keys, []string{c.key}) {
				t.Errorf("read the keys %q from %q, want %q", keys, c.line, c.key)
			}
			if etags[c.key] != c.etag {
				t.Errorf("read the ETag %q from %q, want %q", etags[c.key], c.line, c.etag)
			}
		})
	}
}

func TestReadListingSkipsBlankLinesAndPrefixes(t *testing.T) {
	// A listing that is not recursive prints each common prefix as a
	// DIR line with a blank timestamp. A prefix is not an object.
	listing := "\n" + fmt.Sprintf("%16s %12s  %-35s  %-11s  %s", "", "DIR", "", "", "s3://releases.liken.sh/sources/") +
		"\n\n" + s3cmdLine("1234", pageMD5, "STANDARD", "s3://releases.liken.sh/index.html") + "\n"

	keys, _, err := ReadListing(strings.NewReader(listing))
	if err != nil {
		t.Fatalf("reading the listing: %v", err)
	}
	if !slices.Equal(keys, []string{"index.html"}) {
		t.Errorf("read the keys %q, want only index.html", keys)
	}
}

func TestReadListingRefusesALineItCannotRead(t *testing.T) {
	cases := []struct {
		name string
		line string
	}{
		{"a timestamp in another format", "11/12/2026 14:02         1234  " + pageMD5 + "  s3://releases.liken.sh/index.html"},
		{"a column too many", s3cmdLine("1234", pageMD5, "STANDARD", "extra  s3://releases.liken.sh/index.html")},
		{"a URI with no key", s3cmdLine("1234", pageMD5, "STANDARD", "s3://releases.liken.sh")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, _, err := ReadListing(strings.NewReader(c.line + "\n"))
			if err == nil || !strings.Contains(err.Error(), c.line) {
				t.Errorf("reading %q returned %v, want an error that quotes the line", c.line, err)
			}
		})
	}
}
