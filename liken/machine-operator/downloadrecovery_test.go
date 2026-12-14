package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/machine"
)

type slotFiles map[string][]byte

func filesForRelease(r *fakeRelease, layer string) slotFiles {
	files := slotFiles(maps.Clone(r.artifacts))
	files["release.yaml"] = r.document
	files[machine.LayerName] = []byte(layer)
	sum := sha256.Sum256([]byte(layer))
	files[machine.LayerSidecarName] = machine.FormatLayerSidecar(hex.EncodeToString(sum[:]))
	return files
}

func (files slotFiles) install(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatalf("writing %s: %v", name, err)
		}
	}
	return dir
}

func (files slotFiles) check(t *testing.T, slot, dir string) {
	t.Helper()
	for name, want := range files {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("slot %s has %s = %q (error %v), want %q", slot, name, got, err, want)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != len(files) {
		t.Errorf("slot %s contains %v (error %v), want only the release and deployment files", slot, entries, err)
	}
}

type interruptedDownload struct {
	when  string
	files slotFiles
}

func interruptedDownloads(target slotFiles) []interruptedDownload {
	files := filesForRelease(makeRelease("0.0.9"), "previous deployment")
	// A retarget can leave a new kernel beside the old
	// document and initramfs if the writer skips document removal.
	mixed := maps.Clone(files)
	mixed["vmlinuz"] = target["vmlinuz"]
	damaged := maps.Clone(target)
	damaged["vmlinuz"] = files["vmlinuz"]
	cases := []interruptedDownload{
		{"new kernel beside the old document", mixed},
		{"old kernel beside the target document", damaged},
	}
	delete(files, "release.yaml")
	for _, name := range []string{"vmlinuz", "liken.cpio", machine.LayerName, machine.LayerSidecarName, "release.yaml"} {
		data := target[name]
		files[name+".partial"] = data[:len(data)/2]
		cases = append(cases, interruptedDownload{"writing " + name, maps.Clone(files)})
		files[name+".partial"] = data
		cases = append(cases, interruptedDownload{"before renaming " + name, maps.Clone(files)})
		delete(files, name+".partial")
		files[name] = data
		cases = append(cases, interruptedDownload{"after renaming " + name, maps.Clone(files)})
	}
	return cases
}

func releaseRecord(t *testing.T, r *fakeRelease, slot string) []byte {
	t.Helper()
	raw, _, err := machine.RenderSystemRelease(r.version, slot, r.digest)
	if err != nil {
		t.Fatalf("rendering the record of %s on slot %s: %v", r.version, slot, err)
	}
	return raw
}

func retryDownload(t *testing.T, root, a, b string, proven, target *fakeRelease) {
	t.Helper()
	doc := clusterWithTarget(target.version)
	doc.Spec.Releases.Source = apiservertest.Host + "/releases"
	doc.Spec.Releases.Catalog = []cluster.ReleaseCatalogEntry{{Version: target.version, Digest: target.digest}}
	fetch, cond, ok := releaseToFetch(doc, slotBackedFacts(proven.version, "A"))
	if !ok {
		t.Fatalf("after restart got %s, want a download of %s", cond.Reason, target.version)
	}
	mounts := map[string]string{machine.SystemSlotDir("A"): a, machine.SystemSlotDir("B"): b}
	fetch.activeSlotDir, fetch.slotDir = mounts[fetch.activeSlotDir], mounts[fetch.slotDir]
	if fetch.activeSlotDir == "" || fetch.slotDir == "" {
		t.Fatalf("the download names an unknown mount for slot %s", fetch.slot)
	}
	f := fetcherFor(serveRelease(t, new(atomic.Int64), target))
	store := machine.SystemReleases(root)
	stage := func(snap fetchSnapshot) {
		c := decideSystemStaging(fetch, snap, autoMachine(), nil, readStagedHash(store), turnAwaiting)
		carryOutConvergence(c, store, t.TempDir(), "system release", testNow, nil)
	}
	stage(f.Ensure(fetch))
	if raw, err := store.LoadStaged(); err != nil || raw != nil {
		t.Errorf("while downloading, staged %q (error %v), want no record until verification", raw, err)
	}
	stage(awaitSettled(f))
}

func checkDownloadRecovery(t *testing.T, cut interruptedDownload, retry *fakeRelease, layer string) {
	t.Helper()
	proven := makeRelease("0.1.0")
	root := t.TempDir()
	wantA := filesForRelease(proven, layer)
	a, b := wantA.install(t), cut.files.install(t)
	record := releaseRecord(t, proven, "A")
	if err := machine.SystemReleases(root).WriteProven(record); err != nil {
		t.Fatalf("recording the proven release: %v", err)
	}

	retryDownload(t, root, a, b, proven, retry)

	wantA.check(t, "A", a)
	filesForRelease(retry, layer).check(t, "B", b)
	store := machine.SystemReleases(root)
	if got, err := store.LoadProven(); err != nil || !bytes.Equal(got, record) {
		t.Errorf("proven record = %q (error %v), want %q", got, err, record)
	}
	want := releaseRecord(t, retry, "B")
	if got, err := store.LoadStaged(); err != nil || !bytes.Equal(got, want) {
		t.Errorf("staged record = %q (error %v), want %q", got, err, want)
	}
}

func TestInterruptedDownloadStagesOnlyTheVerifiedTarget(t *testing.T) {
	const layer = "current deployment"
	target := makeRelease("0.2.0")
	other := makeRelease("0.3.0")
	for _, cut := range interruptedDownloads(filesForRelease(target, layer)) {
		t.Run(cut.when+"/same target", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				checkDownloadRecovery(t, cut, target, layer)
			})
		})
		t.Run(cut.when+"/different target", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				checkDownloadRecovery(t, cut, other, layer)
			})
		})
	}
}
