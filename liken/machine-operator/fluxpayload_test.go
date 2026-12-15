package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/machine"
)

func bootableFluxRelease(version string) *fakeRelease {
	r := fluxRelease(version)
	for _, name := range []string{"boot.cpio", "microcode.cpio", "liken.sqfs"} {
		raw := []byte("the " + name + " from " + version)
		r.artifacts[name] = raw
		r.document = fmt.Appendf(r.document, "  - name: %s\n    sha256: %s\n    size: %d\n", name, machine.ManifestHash(raw), len(raw))
	}
	r.digest = "sha256:" + machine.ManifestHash(r.document)
	return r
}

func populateFluxPayload(t *testing.T, dir string, release *fakeRelease) {
	t.Helper()
	for name, raw := range release.artifacts {
		if err := os.WriteFile(filepath.Join(dir, name), raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	layer := []byte("the deployment layer")
	for name, raw := range map[string][]byte{
		machine.LayerName:        layer,
		machine.LayerSidecarName: machine.FormatLayerSidecar(machine.ManifestHash(layer)),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func payloadFixture(t *testing.T) (*cluster.Cluster, *machine.MachineStatus) {
	t.Helper()
	_, live := fluxTransferPass(t)
	facts, err := factsTree.ReadHost()
	if err != nil {
		t.Fatal(err)
	}
	if err := settleSystemReleaseLifecycle(stateDir, facts, nil); err != nil {
		t.Fatal(err)
	}
	return live, facts
}

func TestFluxPayloadVerificationOnlyOnRequestAndOncePerSlotContents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		live, facts := payloadFixture(t)
		request := live.Spec.FluxSyncTransfer
		live.Spec.FluxSyncTransfer = nil
		live.Spec.Features = map[string]*cluster.FeatureConfig{"flux": {"repository": "ssh://git@forge.example/fleet.git"}}
		var wakes atomic.Int32
		f := &fetcher{wake: func() { wakes.Add(1) }}
		got := fluxSyncProof(live, facts, f)
		synctest.Wait()
		if got.CheckedID != "" || got.Problem != "" || wakes.Load() != 0 {
			t.Fatalf("ordinary observation requested hashing, %+v, wakes %d", got, wakes.Load())
		}
		live.Spec.FluxSyncTransfer = request
		first := fluxSyncProof(live, facts, f)
		if first.CheckedID != "" || first.Problem == "" {
			t.Fatalf("first pass claimed a payload it had not checked, %+v", first)
		}
		synctest.Wait()
		second := fluxSyncProof(live, facts, f)
		third := fluxSyncProof(live, facts, f)
		synctest.Wait()
		if second.CheckedID != fluxTransition || second.Problem != "" || third.CheckedID != fluxTransition || wakes.Load() != 1 {
			t.Fatalf("got %+v then %+v with %d wakes, want one verification", second, third, wakes.Load())
		}
		live.Spec.FluxSyncTransfer.ID = "11112233-4455-6677-8899-aabbccddeeff"
		if got := fluxSyncProof(live, facts, f); got.CheckedID != "" || got.Problem == "" {
			t.Fatalf("new request inherited a previous result, %+v", got)
		}
		synctest.Wait()
		if got := fluxSyncProof(live, facts, f); got.CheckedID != live.Spec.FluxSyncTransfer.ID || wakes.Load() != 2 {
			t.Fatalf("new request missing its own result, %+v", got)
		}
		if got := fluxSyncProof(live, facts, &fetcher{}); got.CheckedID != "" || got.Problem == "" {
			t.Fatalf("new process inherited an old result, %+v", got)
		}
		synctest.Wait()
	})
}

func TestFluxPayloadVerificationRefusesChangedFiles(t *testing.T) {
	for _, tc := range []struct {
		slot, file string
		missing    bool
	}{
		{"A", "vmlinuz", true},
		{"B", "boot.cpio", false},
		{"B", "microcode.cpio", true},
		{"A", "liken.sqfs", false},
		{"B", machine.LayerName, false},
		{"B", machine.LayerSidecarName, true},
		{"A", machine.LayerSidecarName, false},
	} {
		t.Run(tc.slot+"/"+tc.file, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				live, facts := payloadFixture(t)
				f := &fetcher{}
				fluxSyncProof(live, facts, f)
				synctest.Wait()
				if proof := fluxSyncProof(live, facts, f); proof.CheckedID != fluxTransition {
					t.Fatalf("initial proof failed, %+v", proof)
				}
				path := filepath.Join(systemSlotDir(tc.slot), tc.file)
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if tc.missing {
					err = os.Remove(path)
				} else {
					changed := append([]byte(nil), raw...)
					changed[0] ^= 1
					err = os.WriteFile(path, changed, 0o644)
				}
				if err != nil {
					t.Fatal(err)
				}
				if proof := fluxSyncProof(live, facts, f); proof.CheckedID != "" || proof.Problem == "" {
					t.Fatalf("a changed slot retained its proof, %+v", proof)
				}
				synctest.Wait()
				if proof := fluxSyncProof(live, facts, f); proof.CheckedID != "" || !strings.Contains(proof.Problem, "slot "+tc.slot) || !strings.Contains(proof.Problem, tc.file) {
					t.Fatalf("failed to name the damaged slot and file, %+v", proof)
				}
				if err := os.WriteFile(path, raw, 0o644); err != nil {
					t.Fatal(err)
				}
				fluxSyncProof(live, facts, f)
				synctest.Wait()
				if proof := fluxSyncProof(live, facts, f); proof.CheckedID != fluxTransition || proof.Problem != "" {
					t.Fatalf("repair did not restore proof, %+v", proof)
				}
			})
		})
	}
}

func TestFluxPayloadSlotEventForgetsTheVerification(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		live, facts := payloadFixture(t)
		var wakes atomic.Int32
		f := &fetcher{wake: func() { wakes.Add(1) }}
		f.fluxSlotChanged("A", true)
		if wakes.Load() != 0 {
			t.Fatal("a host with no request woke for a slot event")
		}
		fluxSyncProof(live, facts, f)
		synctest.Wait()
		if got := fluxSyncProof(live, facts, f); got.CheckedID != fluxTransition {
			t.Fatalf("initial proof failed, %+v", got)
		}
		f.fluxSlotChanged("B", true)
		if wakes.Load() != 2 {
			t.Fatalf("got %d wakes after the slot changed", wakes.Load())
		}
		if got := fluxSyncProof(live, facts, f); got.CheckedID != "" {
			t.Fatalf("mutation left old proof, %+v", got)
		}
		synctest.Wait()
		f.fluxSlotChanged("B", false)
		if got := fluxSyncProof(live, facts, f); got.CheckedID != "" || !strings.Contains(got.Problem, "slot B") {
			t.Fatalf("unwatched slot retained proof, %+v", got)
		}
	})
}

func TestFluxPayloadStaleStatusCannotStageOnStartup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, live := fluxTransferPass(t)
		live.Status.FluxSyncTransfer.ApprovedID = fluxTransition
		putFluxObject(t, p, kubernetes.ClustersPath+"/lab", live)
		m, err := p.machine("node-1")
		if err != nil {
			t.Fatal(err)
		}
		m.Status.FluxSyncTransfer = &machine.FluxSyncTransferStatus{
			Protocol: "1", CheckedID: fluxTransition, RetiredID: fluxTransition,
			BootID: machine.BootID(machine.BootStatus{Time: &claimPassBoot}),
			SlotA:  live.Spec.Releases.Catalog[0].Digest, SlotB: live.Spec.Releases.Catalog[1].Digest,
		}
		first, _ := rebootPassFrom(t, p.reader, m)
		got := first.Status.FluxSyncTransfer
		if got == nil || got.CheckedID != "" || got.RetiredID != "" || got.Problem == "" {
			t.Fatalf("new operator trusted previous proof, %+v", got)
		}
		if raw, err := machine.ClusterManifests(stateDir).LoadStaged(); err != nil || raw != nil {
			t.Fatalf("a prior proof staged %q, %v", raw, err)
		}
		synctest.Wait()
	})
}

func TestFluxPayloadAdoptedHostSkipsVerificationUntilProofChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		live, facts := payloadFixture(t)
		live.Status.FluxSyncTransfer = cluster.FluxSyncTransferStatus{
			ApprovedID: fluxTransition, ActiveID: fluxTransition, AdoptedID: fluxTransition,
		}
		for _, dir := range []string{stateDir, systemSlotDir("A"), systemSlotDir("B")} {
			markFluxRetired(t, dir)
		}
		ack := machine.FluxSyncAck{ID: fluxTransition, BootID: machine.BootID(facts.Boot)}
		if err := factsTree.WriteFluxSyncTransfer(ack); err != nil {
			t.Fatal(err)
		}
		var wakes atomic.Int32
		f := &fetcher{wake: func() { wakes.Add(1) }}
		got := fluxSyncProof(live, facts, f)
		synctest.Wait()
		if got.Problem != "" || got.RetiredID != fluxTransition || got.CheckedID != "" || wakes.Load() != 0 {
			t.Fatalf("operator restart rechecked retired slot payloads, %+v with %d wakes", got, wakes.Load())
		}
		live.Status.FluxSyncTransfer = cluster.FluxSyncTransferStatus{}
		changed := fluxSyncProof(live, facts, f)
		synctest.Wait()
		if changed.Problem == "" || changed.CheckedID != "" || wakes.Load() != 1 {
			t.Fatalf("status loss reused old verification, %+v with %d wakes", changed, wakes.Load())
		}
	})
}

func TestFluxPayloadAdoptionAloneCannotBypassLocalVerification(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		live, facts := payloadFixture(t)
		live.Status.FluxSyncTransfer = cluster.FluxSyncTransferStatus{
			ApprovedID: fluxTransition, ActiveID: fluxTransition, AdoptedID: fluxTransition,
		}
		var wakes atomic.Int32
		f := &fetcher{wake: func() { wakes.Add(1) }}
		got := fluxSyncProof(live, facts, f)
		synctest.Wait()
		if got.Problem == "" || got.CheckedID != "" || wakes.Load() != 1 {
			t.Fatalf("a new host trusted adoption without local proof, %+v with %d wakes", got, wakes.Load())
		}
	})
}

func TestFluxPayloadRefusesAnIncompleteReleaseDocument(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		live, facts := payloadFixture(t)
		partial := fluxRelease("0.2.0")
		path := filepath.Join(systemSlotDir("B"), "release.yaml")
		if err := os.WriteFile(path, partial.document, 0o644); err != nil {
			t.Fatal(err)
		}
		live.Spec.Releases.Catalog[1].Digest = partial.digest
		f := &fetcher{}
		fluxSyncProof(live, facts, f)
		synctest.Wait()
		got := fluxSyncProof(live, facts, f)
		if got.CheckedID != "" || !strings.Contains(got.Problem, "does not list") {
			t.Fatalf("release missing a required artifact, %+v", got)
		}
	})
}
