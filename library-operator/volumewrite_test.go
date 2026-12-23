package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAWriteLandsAndLeavesNoTemporary(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "movie.nfo")

	if err := newVolumeWriter("movies-enrich").write(target, []byte("<movie></movie>")); err != nil {
		t.Fatal(err)
	}

	if got := readFileString(t, target); got != "<movie></movie>" {
		t.Errorf("wrote %q, want the document", got)
	}
	if left := namesIn(t, dir); len(left) != 1 || left[0] != "movie.nfo" {
		t.Errorf("the directory holds %v, want the target alone", left)
	}
}

// A media server's library monitor reads a new name beside a video as new
// media, and Jellyfin 12 refreshes the whole folder when one appears. Jellyfin
// and the scanner here both skip a name that starts with a dot, so every
// temporary this writer makes, a file's or a tool's staging directory, starts
// with one.
func TestEveryTemporaryIsHiddenFromALibraryMonitor(t *testing.T) {
	dir := t.TempDir()
	writer := newVolumeWriter("movies-trickplay")
	staging, err := writer.stageTree(filepath.Join(dir, "Film [1999].trickplay"))
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name      string
		temporary string
	}{
		{name: "a tool's staging directory", temporary: staging},
		{name: "a file's temporary", temporary: writer.temporary(filepath.Join(dir, "movie.nfo"))},
		{name: "the temporary of a replaced file", temporary: writer.temporary(filepath.Join(dir, "poster.jpg.earlier"))},
	} {
		t.Run(test.name, func(t *testing.T) {
			if base := filepath.Base(test.temporary); !strings.HasPrefix(base, ".") || filepath.Dir(test.temporary) != dir {
				t.Errorf("temporary = %q, want a name beside its target that starts with a dot", test.temporary)
			}
		})
	}
}

func TestAWriteReplacesAFileThatIsAlreadyThere(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "probe.yaml")
	writeFile(t, target, "attempts: []\n")

	if err := newVolumeWriter("movies-enrich").write(target, []byte("attempts:\n- path: a\n")); err != nil {
		t.Fatal(err)
	}

	if got := readFileString(t, target); got != "attempts:\n- path: a\n" {
		t.Errorf("wrote %q, want the second document", got)
	}
}

func TestAWriteIntoADirectoryCreatesTheDirectory(t *testing.T) {
	dir := t.TempDir()

	if err := newVolumeWriter("movies-enrich").writeInto(filepath.Join(dir, likenDirectory), "probe.yaml", []byte("x")); err != nil {
		t.Fatal(err)
	}

	if got := readFileString(t, filepath.Join(dir, likenDirectory, "probe.yaml")); got != "x" {
		t.Errorf("wrote %q, want the document", got)
	}
}

func TestAWriteFailsWhereTheDirectoryDoesNotExist(t *testing.T) {
	target := filepath.Join(t.TempDir(), "missing", "movie.nfo")

	if err := newVolumeWriter("movies-enrich").write(target, []byte("<movie/>")); err == nil {
		t.Error("the write reported no error, want one")
	}
}

func TestOnlyANameWithTheTemporaryMarkIsRemoved(t *testing.T) {
	cases := []struct {
		name    string
		file    string
		removed bool
	}{
		{name: "a temporary this package made", file: "movie.nfo" + likenTempMark + "movies-enrich", removed: true},
		{name: "the .nfo file itself", file: "movie.nfo", removed: false},
		{name: "a video file", file: "The Long Survey (1982).mkv", removed: false},
		{name: "a name that only looks like a temporary", file: "liken-tmp-movies-enrich", removed: false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, test.file)
			writeFile(t, path, "held")

			err := newVolumeWriter("movies-enrich").removeTemporary(path)

			if (err == nil) != test.removed {
				t.Fatalf("remove err = %v, want removed = %v", err, test.removed)
			}
			if _, statErr := os.Stat(path); (statErr == nil) == test.removed {
				t.Errorf("the file exists = %v, want %v", statErr == nil, !test.removed)
			}
		})
	}
}

// The document under the edit tests. It carries elements no reader in this
// repository knows, because those are the bytes an edit must not move.
const nfoWithUnknownElements = `<?xml version="1.0" encoding="utf-8"?>
<movie>
  <title>The Long Survey</title>
  <lockdata>false</lockdata>
  <criticrating>84</criticrating>
  <uniqueid type="imdb">tt9001002</uniqueid>
  <art>
    <poster>/volume/poster.jpg</poster>
  </art>
</movie>
`

func TestAnEditLeavesEveryOtherByteAsItWas(t *testing.T) {
	inserted := `<uniqueid type="tmdb" default="true">1002</uniqueid>`

	edited, err := editElement([]byte(nfoWithUnknownElements), xmlElement{name: "uniqueid", attribute: "type", value: "tmdb"}, []byte(inserted))
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(string(edited), inserted) {
		t.Fatalf("the edit did not insert the element:\n%s", edited)
	}
	rest := strings.Replace(string(edited), "  "+inserted+"\n", "", 1)
	if rest != nfoWithUnknownElements {
		t.Errorf("the edit moved other bytes:\n%s", rest)
	}
}

func TestAnEditReplacesTheElementItNames(t *testing.T) {
	cases := []struct {
		name     string
		document string
		element  xmlElement
		want     string
	}{
		{
			name:     "an element the document already holds",
			document: "<movie>\n  <fileinfo>old</fileinfo>\n</movie>\n",
			element:  xmlElement{name: "fileinfo"},
			want:     "<movie>\n  <NEW/>\n</movie>\n",
		},
		{
			name:     "a self-closing element",
			document: "<movie>\n  <fileinfo/>\n</movie>\n",
			element:  xmlElement{name: "fileinfo"},
			want:     "<movie>\n  <NEW/>\n</movie>\n",
		},
		{
			name:     "an element the document does not hold",
			document: "<movie>\n  <title>X</title>\n</movie>\n",
			element:  xmlElement{name: "fileinfo"},
			want:     "<movie>\n  <title>X</title>\n  <NEW/>\n</movie>\n",
		},
		{
			name:     "a document with no whitespace at all",
			document: "<movie><title>X</title></movie>",
			element:  xmlElement{name: "fileinfo"},
			want:     "<movie><title>X</title><NEW/></movie>",
		},
		{
			name:     "the uniqueid of one provider beside another's",
			document: "<movie>\n  <uniqueid type=\"imdb\">tt1</uniqueid>\n  <uniqueid type=\"tmdb\">1</uniqueid>\n</movie>\n",
			element:  xmlElement{name: "uniqueid", attribute: "type", value: "tmdb"},
			want:     "<movie>\n  <uniqueid type=\"imdb\">tt1</uniqueid>\n  <NEW/>\n</movie>\n",
		},
		{
			name:     "a uniqueid no provider in the document carries",
			document: "<movie>\n  <uniqueid type=\"imdb\">tt1</uniqueid>\n</movie>\n",
			element:  xmlElement{name: "uniqueid", attribute: "type", value: "tmdb"},
			want:     "<movie>\n  <uniqueid type=\"imdb\">tt1</uniqueid>\n  <NEW/>\n</movie>\n",
		},
		{
			name:     "an element nested deeper than the root's children",
			document: "<movie>\n  <art>\n    <fileinfo>deep</fileinfo>\n  </art>\n</movie>\n",
			element:  xmlElement{name: "fileinfo"},
			want:     "<movie>\n  <art>\n    <fileinfo>deep</fileinfo>\n  </art>\n  <NEW/>\n</movie>\n",
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			edited, err := editElement([]byte(test.document), test.element, []byte("<NEW/>"))
			if err != nil {
				t.Fatal(err)
			}
			if string(edited) != test.want {
				t.Errorf("edited to\n%q\nwant\n%q", edited, test.want)
			}
		})
	}
}

func TestAnEditRefusesADocumentItCannotRead(t *testing.T) {
	cases := []struct {
		name     string
		document string
	}{
		{name: "a document that is not XML", document: "this is not xml <<<"},
		{name: "a document with no root element", document: "<?xml version=\"1.0\"?>\n"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if _, err := editElement([]byte(test.document), xmlElement{name: "fileinfo"}, []byte("<NEW/>")); err == nil {
				t.Error("the edit reported no error, want one")
			}
		})
	}
}

// The calls that would let an enricher lose a file on the volume, which only
// the write door may make. phasemarks.go makes them on the phases volume, an
// emptyDir of the Job's own that holds no media, so the rule leaves it out.
var forbiddenVolumeCalls = []string{"os.Remove(", "os.RemoveAll(", "os.Truncate(", "os.Rename("}

func TestOnlyTheWritePackageRemovesRenamesOrTruncates(t *testing.T) {
	if found := forbiddenCallsInPackage(t); len(found) > 0 {
		t.Errorf("found %v, want every one of them in volumewrite.go alone", found)
	}
}

// forbiddenCallsInPackage reads every file the rule covers and names each
// forbidden call it carries, so the test itself stays one assertion.
func forbiddenCallsInPackage(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") ||
			name == "volumewrite.go" || name == "phasemarks.go" {
			continue
		}
		source, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, call := range forbiddenVolumeCalls {
			if strings.Contains(string(source), call) {
				found = append(found, name+": "+call)
			}
		}
	}
	return found
}

// The two read helpers the enrichment tests share. They fail the test instead
// of handing back an error every case would have to answer.
func readFileString(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func namesIn(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

// The block the probe marshals already carries the indentation of its own
// first line, so the edit indents it once and never twice.
func TestAnInsertedBlockTakesTheSiblingIndentationOnce(t *testing.T) {
	document := "<episodedetails>\n  <title>Tin Roof</title>\n</episodedetails>\n"
	replacement := "  <fileinfo>\n    <streamdetails></streamdetails>\n  </fileinfo>"

	edited, err := editElement([]byte(document), xmlElement{name: "fileinfo"}, []byte(replacement))
	if err != nil {
		t.Fatal(err)
	}

	want := "<episodedetails>\n  <title>Tin Roof</title>\n" +
		"  <fileinfo>\n    <streamdetails></streamdetails>\n  </fileinfo>\n</episodedetails>\n"
	if string(edited) != want {
		t.Errorf("edited to\n%q\nwant\n%q", edited, want)
	}
}

func TestAnEditKeepsTheByteOrderMarkTheDocumentOpensWith(t *testing.T) {
	document := byteOrderMark + "<movie>\n  <title>Glass Tide</title>\n</movie>\n"

	edited, err := editElement([]byte(document), xmlElement{name: "fileinfo"}, []byte("<NEW/>"))
	if err != nil {
		t.Fatal(err)
	}

	want := byteOrderMark + "<movie>\n  <title>Glass Tide</title>\n  <NEW/>\n</movie>\n"
	if string(edited) != want {
		t.Errorf("edited to\n%q\nwant\n%q", edited, want)
	}
}

// The tree remove refuses every name that does not carry the temporary mark,
// so no path in this binary can take a directory a person filled.
func TestATreeRemoveRefusesANameWithNoTemporaryMark(t *testing.T) {
	root := t.TempDir()
	held := filepath.Join(root, "One (2001).trickplay")
	writeFile(t, filepath.Join(held, "0.jpg"), "a sheet")

	if err := newVolumeWriter("movies-enrich").removeTemporaryTree(held); err == nil {
		t.Error("the remove ran, want a refusal")
	}
	if !fileExistsInTest(t, filepath.Join(held, "0.jpg")) {
		t.Error("the refused remove took the directory")
	}
}

// A staged tree lands under its real name with one rename, and the staging
// directory is gone when it does.
func TestAStagedTreeLandsWithOneRename(t *testing.T) {
	writer := newVolumeWriter("movies-enrich")
	target := filepath.Join(t.TempDir(), "One (2001).trickplay")

	staging, err := writer.stageTree(target)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(staging, "320 - 10x10", "0.jpg"), "a sheet")

	landed, err := writer.createTree(target)
	if err != nil {
		t.Fatal(err)
	}
	if !landed {
		t.Error("the tree did not land, want the rename")
	}
	if got := readFileString(t, filepath.Join(target, "320 - 10x10", "0.jpg")); got != "a sheet" {
		t.Errorf("the sheet reads %q, want the staged bytes", got)
	}
	if fileExistsInTest(t, staging) {
		t.Error("the staging directory is still on the volume")
	}
}

// A target another writer holds is never opened and never replaced. The
// staged tree goes, and the answer says this call landed nothing.
func TestAStagedTreeLeavesATargetThatIsThere(t *testing.T) {
	writer := newVolumeWriter("movies-enrich")
	target := filepath.Join(t.TempDir(), "One (2001).trickplay")
	writeFile(t, filepath.Join(target, "held"), "what the other writer left")

	staging, err := writer.stageTree(target)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(staging, "0.jpg"), "a sheet")

	landed, err := writer.createTree(target)
	if err != nil {
		t.Fatal(err)
	}
	if landed {
		t.Error("the tree landed, want the target left as it was")
	}
	if got := readFileString(t, filepath.Join(target, "held")); got != "what the other writer left" {
		t.Errorf("the file reads %q, want the other writer's bytes", got)
	}
	if fileExistsInTest(t, filepath.Join(target, "0.jpg")) {
		t.Error("a staged file reached the target")
	}
	if fileExistsInTest(t, staging) {
		t.Error("the staging directory is still on the volume")
	}
}

// A tree the volume will not sync or rename is an error, and the staged tree
// goes with it, so nothing of the failed write stays behind.
func TestAStagedTreeThatCannotLandIsAnError(t *testing.T) {
	cases := []struct {
		name  string
		setUp func(t *testing.T, root, staging string)
	}{
		{name: "a staged file that will not open", setUp: func(t *testing.T, root, staging string) {
			t.Helper()
			sheet := filepath.Join(staging, "0.jpg")
			writeFile(t, sheet, "a sheet")
			if err := os.Chmod(sheet, 0o000); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "a folder that takes no rename", setUp: func(t *testing.T, root, staging string) {
			t.Helper()
			writeFile(t, filepath.Join(staging, "0.jpg"), "a sheet")
			if err := os.Chmod(root, 0o555); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(root, 0o755) })
		}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			writer := newVolumeWriter("movies-enrich")
			root := t.TempDir()
			target := filepath.Join(root, "One (2001).trickplay")
			staging, err := writer.stageTree(target)
			if err != nil {
				t.Fatal(err)
			}
			test.setUp(t, root, staging)

			if _, err := writer.createTree(target); err == nil {
				t.Error("the tree landed, want an error")
			}
			if fileExistsInTest(t, target) {
				t.Error("the failed write left the target on the volume")
			}
		})
	}
}

// A target the write door cannot even read about is an error and not a target
// that is not there.
func TestATargetTheDoorCannotReadIsAnError(t *testing.T) {
	writer := newVolumeWriter("movies-enrich")
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "One (2001)"), "a file where the folder goes")

	if _, err := writer.createTree(filepath.Join(root, "One (2001)", "x.trickplay")); err == nil {
		t.Error("the target read as absent, want an error")
	}
}

// A staged tree that is not there reads as an error rather than as an empty
// one, so a rename never lands nothing.
func TestSyncingATreeThatIsNotThereIsAnError(t *testing.T) {
	if err := syncTree(filepath.Join(t.TempDir(), "gone")); err == nil {
		t.Error("the sync ran, want an error")
	}
}

func TestOnlyATrickplayMapInALayoutFolderIsRemoved(t *testing.T) {
	cases := []struct {
		name string
		path string
		want bool
	}{
		{name: "the map in the layout folder", want: true,
			path: "/media/One (2001).trickplay/320 - 10x10/tiles.vtt"},
		{name: "a map whose grandparent is no trickplay directory",
			path: "/media/One (2001)/320 - 10x10/tiles.vtt"},
		{name: "a map directly under the trickplay directory",
			path: "/media/One (2001).trickplay/tiles.vtt"},
		{name: "a sheet in the layout folder",
			path: "/media/One (2001).trickplay/320 - 10x10/0.jpg"},
		{name: "a subtitle beside the video",
			path: "/media/One (2001)/One (2001).vtt"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := isTrickplayMap(test.path); got != test.want {
				t.Errorf("isTrickplayMap(%q) = %v, want %v", test.path, got, test.want)
			}
		})
	}
}

func TestTheTrickplayDoorRemovesTheMapAndLeavesTheSheet(t *testing.T) {
	layout := filepath.Join(t.TempDir(), "One (2001)"+trickplayExtension, trickplayTilesFolder())
	writeFile(t, filepath.Join(layout, trickplayMapName), "WEBVTT\n")
	writeFile(t, filepath.Join(layout, "0.jpg"), "sheet")
	writer := newVolumeWriter("movies-enrich")

	if err := writer.removeTrickplayMap(filepath.Join(layout, trickplayMapName)); err != nil {
		t.Fatal(err)
	}

	if err := writer.removeTrickplayMap(filepath.Join(layout, "0.jpg")); err == nil {
		t.Error("the door removed a sheet, want it refused")
	}
	if left := namesIn(t, layout); len(left) != 1 || left[0] != "0.jpg" {
		t.Errorf("the layout folder holds %v, want the sheet alone", left)
	}
}

// The two doors a merge takes refuse every path that is not theirs, so no
// merge can take a file a person keeps.
func TestTheMergeDoorsRefuseEveryOtherPath(t *testing.T) {
	root := t.TempDir()
	writer := newVolumeWriter("test")
	person := filepath.Join(root, contributorDirectory("tam-harlow"))
	record := filepath.Join(root, contributorDirectory("tamas-harlow"))
	title := filepath.Join(root, "The Relay (2014)")
	writeFile(t, filepath.Join(person, contributorFileName), "name: Tam Harlow\n")
	writeFile(t, filepath.Join(record, contributorFileName), "mergedInto: .contributors/to/tam-harlow\n")
	writeFile(t, filepath.Join(title, contributorFileName), "mergedInto: .contributors/to/tam-harlow\n")
	writeFile(t, filepath.Join(title, contributorBiographyName), "a file of a title")
	writeFile(t, filepath.Join(record, "notes.txt"), "a note")

	for _, dir := range []string{person, title} {
		if err := writer.removeMergedEntry(dir); err == nil {
			t.Errorf("the remove took %s, want a refusal", dir)
		}
	}
	moves := [][2]string{
		{filepath.Join(title, contributorBiographyName), filepath.Join(person, contributorBiographyName)},
		{filepath.Join(record, "notes.txt"), filepath.Join(person, "notes.txt")},
	}
	for _, move := range moves {
		if _, err := writer.moveContributorFile(move[0], move[1]); err == nil {
			t.Errorf("the move took %s, want a refusal", move[0])
		}
	}
	if err := writer.removeMergedEntry(record); err != nil {
		t.Errorf("the remove refused the record: %v", err)
	}
}

func TestAWriteDoesNotFollowALinkAtItsTemporary(t *testing.T) {
	writer, target := newVolumeWriter("movies-walk"), filepath.Join(t.TempDir(), "dialogue.yaml")
	theirs := filepath.Join(t.TempDir(), "theirs")
	writeFile(t, theirs, "a person's own file")
	if err := os.Symlink(theirs, writer.temporary(target)); err != nil {
		t.Fatal(err)
	}

	err := writer.write(target, []byte("ours"))

	if err == nil {
		t.Error("the write through the link gave no error")
	}
	if got := readFileString(t, theirs); got != "a person's own file" {
		t.Errorf("the file outside is now %q", got)
	}
}
