package releases

// Tests for which files an index run writes. Index renders every page
// and writes only the ones whose bytes differ from what the channel's
// listing reports, so each test lists the channel as storage would
// after a previous run, changes something, and checks which files the
// next run writes.

import (
	"crypto/md5"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// uploadedETags indexes a channel and returns the ETag that object
// storage would list for each file after an upload of the output: the
// MD5 of the file's bytes, as storage reports it for an object sent in
// one part.
func uploadedETags(t *testing.T, source string, keys []string) map[string]string {
	t.Helper()
	dir := t.TempDir()
	if err := Index(source, keys, nil, dir, nil); err != nil {
		t.Fatalf("indexing the channel: %v", err)
	}
	etags := map[string]string{}
	for _, key := range writtenKeys(t, dir) {
		raw, err := os.ReadFile(filepath.Join(dir, key))
		if err != nil {
			t.Fatalf("reading %s: %v", key, err)
		}
		etags[key] = fmt.Sprintf("%x", md5.Sum(raw))
	}
	return etags
}

// writtenKeys lists the files under an output directory by the keys
// they would be uploaded to, sorted.
func writtenKeys(t *testing.T, dir string) []string {
	t.Helper()
	keys := []string{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		keys = append(keys, filepath.ToSlash(rel))
		return err
	})
	if err != nil {
		t.Fatalf("listing the output directory: %v", err)
	}
	slices.Sort(keys)
	return keys
}

func TestIndexWritesOnlyTheFilesTheListingDoesNotMatch(t *testing.T) {
	const page = "2026.07.14-001/index.html"
	cases := []struct {
		name   string
		listed func(etags map[string]string)
		want   []string
	}{
		{
			name:   "an unchanged channel",
			listed: func(map[string]string) {},
			want:   []string{},
		},
		{
			// S3 lists ETags in lowercase hex, but nothing promises it.
			name:   "a page whose matching ETag is in uppercase",
			listed: func(etags map[string]string) { etags[page] = strings.ToUpper(etags[page]) },
			want:   []string{},
		},
		{
			name:   "a page whose bytes differ",
			listed: func(etags map[string]string) { etags[page] = fmt.Sprintf("%x", md5.Sum([]byte("stale"))) },
			want:   []string{page},
		},
		{
			// s3cmd sends a file over 15 MiB in parts, and storage then
			// lists an ETag that is not the MD5 of the bytes.
			name:   "a page listed with a multipart ETag",
			listed: func(etags map[string]string) { etags[page] += "-2" },
			want:   []string{page},
		},
		{
			name:   "a page the listing does not have",
			listed: func(etags map[string]string) { delete(etags, page) },
			want:   []string{page},
		},
		{
			name:   "a page listed with no ETag",
			listed: func(etags map[string]string) { etags[page] = "" },
			want:   []string{page},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			source, _, keys := servedReleases(t, "2026.07.14-001", "2026.07.15-001")
			etags := uploadedETags(t, source, keys)
			c.listed(etags)

			// publish.sh uploads the directory whether or not the run
			// wrote anything into it, so Index must create it.
			dir := filepath.Join(t.TempDir(), "pages")
			if err := Index(source, keys, etags, dir, nil); err != nil {
				t.Fatalf("indexing the channel: %v", err)
			}

			if got := writtenKeys(t, dir); !slices.Equal(got, c.want) {
				t.Errorf("the run wrote %v, not %v", got, c.want)
			}
		})
	}
}

func TestIndexWritesThePagesAChangeToTheChannelReaches(t *testing.T) {
	cases := []struct {
		name   string
		change func(t *testing.T, channel string) []string
		want   []string
	}{
		{
			// The new release gains a page and a row on the front page
			// and in versions.yaml, and the previous latest loses its
			// badge. The release below that one renders as it did.
			name: "a new release",
			change: func(t *testing.T, channel string) []string {
				rebundleInto(t, channel, "2026.07.16-001")
				return []string{"2026.07.16-001/release.yaml"}
			},
			want: []string{"2026.07.15-001/index.html", "2026.07.16-001/index.html", "index.html", "versions.yaml"},
		},
		{
			name: "a new file in the source mirror",
			change: func(t *testing.T, channel string) []string {
				return []string{"sources/xtables/v0.15.2/iptables-1.8.11.tar.xz"}
			},
			want: []string{"sources/index.html"},
		},
		{
			name: "notes added to an old release",
			change: func(t *testing.T, channel string) []string {
				return []string{notedRelease(t, channel, "2026.07.14-001", "- Fix a thing\n")}
			},
			want: []string{"2026.07.14-001/index.html"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// The mirror already has a file, so the channel has a
			// sources page before the change.
			source, channel, keys := servedReleases(t, "2026.07.14-001", "2026.07.15-001")
			keys = append(keys, "sources/kernel/7.1.2/config")
			etags := uploadedETags(t, source, keys)
			keys = append(keys, c.change(t, channel)...)

			// publish.sh uploads the directory whether or not the run
			// wrote anything into it, so Index must create it.
			dir := filepath.Join(t.TempDir(), "pages")
			if err := Index(source, keys, etags, dir, nil); err != nil {
				t.Fatalf("indexing the channel: %v", err)
			}

			if got := writtenKeys(t, dir); !slices.Equal(got, c.want) {
				t.Errorf("the run wrote %v, not %v", got, c.want)
			}
		})
	}
}

func TestIndexReportsWhatItComparedAndWrote(t *testing.T) {
	// Each channel has two release pages, the front page, and
	// versions.yaml.
	cases := []struct {
		name   string
		listed func(etags map[string]string) map[string]string
		want   string
	}{
		{
			name: "a listing with ETags",
			listed: func(etags map[string]string) map[string]string {
				delete(etags, "index.html")
				etags["versions.yaml"] = fmt.Sprintf("%x", md5.Sum([]byte("stale")))
				return etags
			},
			want: "4 files rendered: 2 match the channel, 1 differs, and 1 has no MD5 in the listing to compare; 2 written\n",
		},
		{
			name:   "bare keys",
			listed: func(map[string]string) map[string]string { return nil },
			want:   "4 files rendered: 0 match the channel, 0 differ, and 4 have no MD5 in the listing to compare; 4 written\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			source, _, keys := servedReleases(t, "2026.07.14-001", "2026.07.15-001")
			etags := c.listed(uploadedETags(t, source, keys))

			var out strings.Builder
			if err := Index(source, keys, etags, t.TempDir(), &out); err != nil {
				t.Fatalf("indexing the channel: %v", err)
			}

			if !strings.Contains(out.String(), c.want) {
				t.Errorf("the run reported %q, which does not contain %q", out.String(), c.want)
			}
		})
	}
}
