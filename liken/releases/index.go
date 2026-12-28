package releases

// This file renders the channel's index pages: a front page listing
// every published release, a page for each release, and a page for
// the source mirror.
//
// Object storage cannot build these pages. The bucket's own ACL is
// private while each object is public-read, so a named path downloads
// anonymously and the root refuses to say what exists. The hostname
// class the channel answers on serves an index document for any
// prefix, and generates no listing of its own. So the pages are
// objects like any other, and something has to write them.
//
// Nothing here is new information. A release document already names
// every artifact with its digest and size, and records the version of
// each component inside. The version list is the set of top-level
// prefixes. Each page is therefore a render of a document the channel
// already serves, which makes the whole tree derived: no digest names
// a page, no machine reads one, and deleting them all would cost the
// channel nothing but its readability. That is what makes a rerun
// safe, and it is why one command both backfills the releases that
// were published before these pages existed and keeps up with each
// new one. Each run renders every page and writes only the ones that
// differ from what the channel serves (changed.go).
//
// Listing the bucket needs a credential and rendering does not, so
// the two are split at the listing: the caller supplies each key with
// the ETag that storage reported for it, and this code fetches only
// public documents. The S3 protocol therefore stays out of the
// toolkit that ships to operators, and a test drives the renderer
// from a list it writes by hand.

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"fmt"
	"html/template"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/liken-sh/liken/brand"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/machine"
)

//go:embed page.html.tmpl index.html.tmpl release.html.tmpl sources.html.tmpl
var pageTemplates embed.FS

// Index renders a channel's pages and writes into outDir the ones the
// channel does not already serve. keys are the channel's object keys
// as its storage lists them, and etags maps a key to the ETag the
// listing reported for it. A page whose key has no ETag is written.
// source is the base URL the channel answers on. The pages link from
// the channel's root, so outDir's contents belong at the root of
// whatever serves them. outDir is created even when no page changed,
// so the caller can upload its contents either way.
func Index(source string, keys []string, etags map[string]string, outDir string, out io.Writer) error {
	if out == nil {
		out = io.Discard
	}
	source = strings.TrimSuffix(source, "/")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}

	versions, notes, sources := readKeys(keys)
	if len(versions) == 0 {
		return fmt.Errorf("the key list has no release")
	}

	// The channel document names which release is marked latest,
	// rather than the highest version in the list. The document is what
	// a polling cluster reads, so a page that disagreed with it would
	// be telling an operator something no machine acts on.
	latest, err := resolveLatest(source)
	if err != nil {
		return err
	}

	channel := &channelView{page: newPage("liken releases"), Source: source, Sources: sources}
	for _, version := range versions {
		release, err := releaseView(source, version, notes[version])
		if err != nil {
			return err
		}
		release.IsLatest = version == latest
		release.HasSources = len(sources) > 0
		channel.Releases = append(channel.Releases, release)
	}

	pages, err := template.ParseFS(pageTemplates, "*.html.tmpl")
	if err != nil {
		return err
	}
	files := &changedFiles{outDir: outDir, etags: etags}
	if err := writePage(files, pages, "index.html.tmpl", channel, "index.html"); err != nil {
		return err
	}
	for _, release := range channel.Releases {
		if err := writePage(files, pages, "release.html.tmpl", release, release.Version+"/index.html"); err != nil {
			return err
		}
	}
	// A channel with no mirror gets no sources page, because an empty
	// page under a license obligation reads as an offer with nothing
	// behind it.
	if len(sources) > 0 {
		mirror := &channelView{page: newPage("liken sources"), Source: source, Sources: sources}
		if err := writePage(files, pages, "sources.html.tmpl", mirror, "sources/index.html"); err != nil {
			return err
		}
	}

	// The versions document is the front page's machine-readable twin,
	// written from the same releases the pages were rendered from
	// (versions.go).
	if err := files.write("versions.yaml", versionsDocument(latest, channel.Releases)); err != nil {
		return err
	}

	fmt.Fprintf(out, "%d releases indexed, latest %s\n", len(channel.Releases), latest)
	fmt.Fprintln(out, files.summary())
	return nil
}

// page is what every template needs, whichever page it renders. The
// stylesheet and the mark are inlined rather than linked: a channel
// page must render whole with no request to any other site (the
// stylesheet section of brand/theme.md says more). The one thing that
// a page fetches is the web fonts that the stylesheet names, from
// /brand/fonts/ on the channel itself. publish.sh uploads them. A page
// is readable without them, in the reader's system font.
type page struct {
	Title      string
	Stylesheet template.CSS
	Mark       template.HTML
}

func newPage(title string) page {
	return page{
		Title:      title,
		Stylesheet: template.CSS(brand.Stylesheet),
		Mark:       template.HTML(brand.Mark),
	}
}

// channelView is the front page's and the sources page's input.
type channelView struct {
	page
	Source   string
	Releases []*releaseInfo
	Sources  []*sourceComponent
}

// releaseInfo is one release's page, and one row of the front page.
type releaseInfo struct {
	page
	Version    string
	Digest     string
	Artifacts  []artifactInfo
	Components []machine.ReleaseComponent
	IsLatest   bool
	HasSources bool
	// Notes is the release's changes list, from the channel's own
	// notes.md beside the release. The notes are announcement prose:
	// no digest pins them and no machine reads them, which is what
	// lets a release published before notes existed gain them later.
	Notes string
}

// bareTagsFrom is the first release whose git tag is the bare
// version. The tags before it carry a v prefix, and tags never move,
// so both forms exist on GitHub permanently. Every field of a
// version is zero-padded, so CompareVersions places any version on
// the correct side of this boundary.
const bareTagsFrom = "2026.08.18-002"

// Tag gives the git tag that names this release on GitHub, in
// whichever form GitHub holds it. Every page is rendered again on
// every release, and any page whose bytes change is written, so this
// link is constructed here, not recorded at publish time, and it must
// stay correct for old releases and new ones alike.
func (r *releaseInfo) Tag() string {
	if api.CompareVersions(r.Version, bareTagsFrom) < 0 {
		return "v" + r.Version
	}
	return r.Version
}

// Component gives one component's version for the front page's
// columns, and an empty string when the release carries no component
// by that name. An older release predates a component that a newer
// one records, and a blank cell is the honest way to show that.
func (r *releaseInfo) Component(name string) string {
	for _, component := range r.Components {
		if component.Name == name {
			return component.Version
		}
	}
	return ""
}

type artifactInfo struct {
	Name   string
	SHA256 string
	Human  string
}

type sourceComponent struct {
	Name     string
	Versions []*sourceVersion
}

type sourceVersion struct {
	Version string
	Files   []sourceFile
}

type sourceFile struct {
	Name string // the file's own name, for the link's text
	Path string // <component>/<version>/<name>, under /sources/
}

// readKeys sorts a channel's object keys into the releases it holds,
// the releases that carry notes, and the source mirror. Anything else
// on the channel, the channel document and the pages themselves
// included, belongs to no listing and is skipped. A key whose first
// segment does not parse as a version is not a release, which is what
// keeps a stray prefix from becoming a page.
func readKeys(keys []string) ([]string, map[string]bool, []*sourceComponent) {
	versions := map[string]bool{}
	notes := map[string]bool{}
	components := map[string]map[string][]sourceFile{}
	for _, key := range keys {
		segments := strings.Split(strings.TrimPrefix(key, "/"), "/")
		switch {
		case len(segments) == 2 && api.ValidVersion(segments[0]) == nil:
			versions[segments[0]] = true
			if segments[1] == "notes.md" {
				notes[segments[0]] = true
			}
		case len(segments) == 4 && segments[0] == "sources":
			component, version, name := segments[1], segments[2], segments[3]
			if components[component] == nil {
				components[component] = map[string][]sourceFile{}
			}
			components[component][version] = append(components[component][version],
				sourceFile{Name: name, Path: component + "/" + version + "/" + name})
		}
	}

	// Newest first: the release an operator wants is nearly always one
	// of the last few, and a rollback needs the one below the top.
	ordered := slices.Collect(maps.Keys(versions))
	slices.SortFunc(ordered, func(a, b string) int { return api.CompareVersions(b, a) })

	// Everything else sorts by name, so that the same channel renders
	// the same bytes on every run.
	var sources []*sourceComponent
	for _, name := range slices.Sorted(maps.Keys(components)) {
		component := &sourceComponent{Name: name}
		for _, version := range slices.Sorted(maps.Keys(components[name])) {
			files := components[name][version]
			slices.SortFunc(files, func(a, b sourceFile) int { return strings.Compare(a.Name, b.Name) })
			component.Versions = append(component.Versions, &sourceVersion{Version: version, Files: files})
		}
		sources = append(sources, component)
	}
	return ordered, notes, sources
}

// releaseView fetches one release's document from the channel and
// arranges it for the page. Fetching over the public URL is also a
// check: a release the channel does not serve gets no page, and the
// error names it. withNotes says the key list saw a notes object
// beside this release, so a fetch that fails then is the same
// disagreement between the listing and the channel, not an old
// release from before notes existed.
func releaseView(source, version string, withNotes bool) (*releaseInfo, error) {
	raw, err := fetchDocument(source + "/" + version + "/release.yaml")
	if err != nil {
		return nil, fmt.Errorf("fetching the release document of %s: %w", version, err)
	}
	release, err := machine.ParseRelease(raw)
	if err != nil {
		return nil, fmt.Errorf("parsing the release document of %s: %w", version, err)
	}
	if release.Metadata.Name != version {
		return nil, fmt.Errorf("the release document under %s is named %s", version, release.Metadata.Name)
	}

	info := &releaseInfo{
		page: newPage("liken " + version),
		// The digest is computed from the document's exact bytes, the
		// same value the release workflow prints and an operator pins
		// in a catalog entry. It is computed here and never read from
		// the channel, because a digest the channel supplied would
		// vouch for nothing.
		Version:    version,
		Digest:     fmt.Sprintf("sha256:%x", sha256.Sum256(raw)),
		Components: release.Components,
	}
	for _, artifact := range release.Artifacts {
		info.Artifacts = append(info.Artifacts, artifactInfo{
			Name:   artifact.Name,
			SHA256: artifact.SHA256,
			Human:  humanSize(artifact.Size),
		})
	}
	if withNotes {
		raw, err := fetchDocument(source + "/" + version + "/notes.md")
		if err != nil {
			return nil, fmt.Errorf("fetching the notes of %s: %w", version, err)
		}
		info.Notes = strings.TrimSpace(string(raw))
	}
	return info, nil
}

// writePage renders one template and hands the page to files under
// the key it is served at.
func writePage(files *changedFiles, pages *template.Template, name string, data any, key string) error {
	var page bytes.Buffer
	if err := pages.ExecuteTemplate(&page, name, data); err != nil {
		return err
	}
	return files.write(key, page.Bytes())
}
