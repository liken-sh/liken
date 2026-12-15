package main

// The restart path applies staged restart-class changes without a
// reboot.
//
// A reboot applies staged documents by running the whole boot again.
// The restart path redoes only what k3s reads when its process
// starts: the boot drop-in, registries.yaml, and feature actuation.
// Init renders these from the staged documents while k3s still runs,
// and then the supervisor restarts the k3s process (k3ssupervisor.go).
// k3s is down for one graceful stop and start, and every container
// keeps running under its shim.
//
// A restart intent only signals that something may be staged. What
// apply applies comes from the staged stores, so a duplicate intent
// finds nothing new, apply returns false, and k3s keeps running. The
// restart path
// and the boot path classify changes with the same code
// (cluster/changes.go). A staged document that needs a reboot stays
// staged for the boot path, and the restart path applies none of it.
//
// A restart writes its facts only when the restarted k3s sends
// READY=1 (k3ssupervisor.go), because machine-operator ends the
// restart's turn when the facts match the staged documents. Facts
// written while k3s was down would end the turn before the new k3s
// served, and cluster-operator would then give the next machine its
// turn. So apply renders the configuration while the old k3s still
// runs, and keeps the facts that the restart will write in pending.
// complete writes those facts when the new k3s is ready.
//
// A restart does not promote the cluster document. The operator
// promotes it when it reads the document that complete publishes,
// which is after k3s has run under it. Until then the restart path
// leaves the attempted marker, as a trial boot does. If the
// machine reboots before the operator promotes it, the next boot finds
// the attempted marker, rejects the document, and runs the proven
// copy. Staged credentials have no trial, and complete promotes the
// ones that the restart applied, as a boot does when it renders them
// (registries.go).

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/machine"
)

// restartState is filled by main during boot. Tests replace the
// function fields, so they run without a kernel to load modules into
// or a network to get addresses from.
type restartState struct {
	root               string
	m                  *machine.Machine
	conns              []*connection
	networkWriteFailed bool
	bootConfigDirty    bool
	restoreAttempt     *string
	tree               machine.FactsTree
	flux               fluxRetirement

	// restarts counts the k3s restarts since boot whose k3s became
	// ready, for the boot/restarts fact. It is in memory, so each boot
	// starts at zero.
	restarts int

	// pending is the facts that the restart writes when its k3s sends
	// READY=1, or nil when no restart waits for READY=1.
	pending *restartFacts

	// The documents k3s runs under now. Boot sets them, and each
	// applied restart replaces them.
	clusterDoc  *cluster.Cluster
	clusterRaw  []byte
	creds       *machine.RegistryCredentials
	credsSource machine.ManifestSource
	// credsHash is the hash of creds. A staged document with this hash
	// is the one that k3s runs, or the one that the restarted k3s will
	// run when it is ready, so a duplicate intent applies nothing.
	credsHash string

	// Paths of manifest files of retracted TeardownJanitor features,
	// which removeQueuedRetractions deletes while k3s is stopped.
	queuedRetractions []string

	writeBootConfig  func(*cluster.Cluster, *machine.Machine, []*connection) (api.Role, error)
	actuateFeatures  func(*cluster.Cluster, string, bool) []machine.FeatureStatus
	renderRegistries func(*cluster.Cluster, *machine.RegistryCredentials) (machine.RegistriesStatus, bool)
	publishCluster   func([]byte) error
}

// restartFacts is the facts that a restart writes when its k3s is
// ready.
type restartFacts struct {
	features   []machine.FeatureStatus
	registries machine.RegistriesStatus

	// A previous operator can overwrite the stage before READY=1.
	// Keep the bytes that rendered the new child's registry settings.
	credsRaw    []byte
	clusterRaw  []byte
	clusterHash string
}

func newRestartState(root string, m *machine.Machine, conns []*connection, tree machine.FactsTree,
	clusterDoc *cluster.Cluster, clusterRaw []byte, creds *machine.RegistryCredentials,
	credsSource machine.ManifestSource, credsHash string) *restartState {
	return &restartState{
		root: root, m: m, conns: conns, tree: tree,
		clusterDoc: clusterDoc, clusterRaw: clusterRaw,
		creds: creds, credsSource: credsSource, credsHash: credsHash,
		writeBootConfig:  writeK3sBootConfig,
		actuateFeatures:  actuateFeatures,
		renderRegistries: renderRegistriesConfig,
		publishCluster:   publishBootClusterManifest,
	}
}

// apply runs when the supervisor receives a restart intent. It loads and
// checks the staged documents and renders their restart-class parts
// while k3s is still running. It returns whether k3s needs to restart.
// It keeps the facts of the restart in pending, and complete writes
// them.
func (s *restartState) apply(intent machine.RestartIntent) (bool, error) {
	if err := s.repairBootConfig(); err != nil {
		return false, err
	}
	stagedCluster, stagedRaw, err := s.stagedClusterDocument()
	if err != nil {
		return false, err
	}
	stagedCreds, credsRaw, err := s.stagedCredentials()
	if err != nil {
		return false, err
	}
	if stagedCluster == nil && stagedCreds == nil {
		fmt.Printf("liken: restart requested (%s), but no staged document has a change that k3s does not already run, so k3s keeps running\n", intent.Reason)
		return false, nil
	}
	fmt.Printf("liken: restart requested: %s\n", intent.Reason)

	facts := &restartFacts{credsRaw: credsRaw}
	clusterDoc, creds := s.clusterDoc, s.creds
	if stagedCreds != nil {
		creds = stagedCreds
	}
	if stagedCluster != nil {
		clusterDoc = stagedCluster
		facts.clusterRaw, facts.clusterHash = stagedRaw, machine.ManifestHash(stagedRaw)
		store := machine.ClusterManifests(s.root)
		previous, err := store.LoadAttempted()
		if err != nil {
			return false, err
		}
		s.bootConfigDirty = true
		if _, err := s.writeBootConfig(stagedCluster, s.m, s.conns); err != nil {
			rejectStagedDocument("cluster", "document", store.Reject, stagedRaw,
				fmt.Sprintf("the staged cluster document does not render a k3s configuration: %v", err))
			return false, s.repairBootConfig()
		}
		s.restoreAttempt = &previous
		if err := store.WriteAttempted(facts.clusterHash); err != nil {
			return false, errors.Join(err, s.repairBootConfig())
		}
	}

	if err := s.flux.ensure(s.root, clusterDoc, stagedCluster != nil); err != nil {
		return false, errors.Join(err, s.repairBootConfig())
	}

	// Credentials and mirrors share one file. Replace it last, while
	// the old k3s still runs, so a failed Cluster write cannot leave a
	// new registry configuration for an unrelated child to pick up.
	registries, ok := s.renderRegistries(clusterDoc, creds)
	if !ok {
		return false, errors.Join(errors.New("could not apply the registry configuration"), s.repairBootConfig())
	}
	s.bootConfigDirty, s.restoreAttempt = false, nil
	facts.registries = registries
	facts.features = s.actuateFeatures(clusterDoc, s.m.Metadata.Name, s.flux.id != "")
	if stagedCluster != nil {
		s.retractFeatureManifests(s.clusterDoc, clusterDoc)
		s.clusterDoc, s.clusterRaw = stagedCluster, stagedRaw
	}
	if stagedCreds != nil {
		s.creds, s.credsSource, s.credsHash = stagedCreds, machine.ManifestSourceStaged, machine.ManifestHash(credsRaw)
	}
	s.pending = facts
	return true, nil
}

// A failed registry write can leave boot.yaml and the attempted marker
// ahead of the running child. Restore both before another restart or a
// replacement after a crash, even if the first repair also fails.
func (s *restartState) repairBootConfig() error {
	if s.restoreAttempt != nil {
		if err := machine.ClusterManifests(s.root).WriteAttempted(*s.restoreAttempt); err != nil {
			return err
		}
		s.restoreAttempt = nil
	}
	if s.bootConfigDirty {
		if _, err := s.writeBootConfig(s.clusterDoc, s.m, s.conns); err != nil {
			return err
		}
		s.bootConfigDirty = false
	}
	return nil
}

// complete writes the facts of the pending restart. The supervisor
// calls it when the restarted k3s sends READY=1, so the facts describe
// a k3s that serves.
//
// A pass of the operator can withdraw a stage as soon as the facts
// match. Write proven credentials before publishing their hash, and
// the running Cluster before publishing its hash.
func (s *restartState) complete() error {
	p := s.pending
	if p == nil {
		return nil
	}
	if p.credsRaw != nil {
		if err := machine.RegistryCredentialsStore(s.root).WriteProven(p.credsRaw); err != nil {
			return fmt.Errorf("proving the applied registry credentials: %w", err)
		}
	}
	if err := errors.Join(
		s.tree.WriteFeatures(p.features),
		s.tree.WriteRegistries(p.registries),
		s.tree.WriteRuntime(runtimeFacts(s.clusterDoc, s.clusterDoc.Role(s.m.Metadata.Name), machineMemoryBytes())),
		s.tree.WriteBootRestarts(s.restarts+1),
	); err != nil {
		return err
	}
	if p.credsRaw != nil {
		if err := s.tree.WriteBootCredentials(machine.ManifestSourceStaged, machine.ManifestHash(p.credsRaw)); err != nil {
			return err
		}
	}
	if p.clusterHash != "" {
		if err := s.publishCluster(p.clusterRaw); err != nil {
			return err
		}
		if err := s.tree.WriteBootClusterManifest(machine.ManifestSourceStaged, p.clusterHash); err != nil {
			return err
		}
	}
	s.pending = nil
	s.restarts++
	return nil
}

// stagedClusterDocument loads and checks the staged cluster document.
// It returns nil when a restart has nothing to apply:
//
//   - No document is staged.
//   - The staged document was already attempted, by an earlier
//     restart or boot. The operator promotes it, or the next boot
//     rejects it.
//   - The document does not parse. This function rejects it.
//   - There is no current document to compare it with.
//   - The document has changes that need a reboot. It stays staged
//     for the boot path, so a restart intent that arrives beside the
//     reboot request does not apply part of it.
func (s *restartState) stagedClusterDocument() (*cluster.Cluster, []byte, error) {
	store := machine.ClusterManifests(s.root)
	raw, err := store.LoadStaged()
	if err != nil || raw == nil {
		return nil, nil, err
	}
	hash := machine.ManifestHash(raw)
	if attempted, err := store.LoadAttempted(); err != nil || attempted == hash {
		return nil, nil, err
	}
	staged, perr := cluster.ParseCluster(raw)
	if perr != nil {
		rejectStagedDocument("cluster", "document", store.Reject,
			raw, fmt.Sprintf("the staged cluster document does not parse: %v", perr))
		return nil, nil, nil
	}
	if s.clusterDoc == nil {
		return nil, nil, nil
	}
	if !cluster.RestartApplies(s.clusterDoc.Spec, staged.Spec) {
		fmt.Println("liken: restart: the staged cluster document needs a reboot to apply, so it stays staged")
		return nil, nil, nil
	}
	return staged, raw, nil
}

// stagedCredentials loads the staged credentials document and
// returns it with its bytes. It returns nil when none is staged, and
// when the staged document is the one that k3s runs or that the
// restarted k3s will run, so a duplicate intent restarts nothing. It
// rejects a document that does not parse, as the boot path does.
func (s *restartState) stagedCredentials() (*machine.RegistryCredentials, []byte, error) {
	store := machine.RegistryCredentialsStore(s.root)
	raw, err := store.LoadStaged()
	if err != nil || raw == nil {
		return nil, nil, err
	}
	hash := machine.ManifestHash(raw)
	if hash == s.credsHash {
		return nil, nil, nil
	}
	creds, perr := machine.ParseRegistryCredentials(raw)
	if perr != nil {
		rejectStagedDocument("registries", "credentials", store.Reject,
			raw, fmt.Sprintf("the staged credentials document does not parse: %v", perr))
		return nil, nil, nil
	}
	return creds, raw, nil
}

// retractFeatureManifests deletes, from k3s's auto-deploy directory,
// the manifest files of each feature that old enables and new does
// not. Deleting a file does not delete what k3s deployed from it,
// because k3s's deploy controller applies the files that exist and
// does not reconcile an Addon whose file is gone. The cluster
// operator's janitor deletes a retracted feature's workloads
// (cluster-operator/janitor.go).
//
// For a TeardownJanitor feature, the files are queued instead, and
// removeQueuedRetractions deletes them after k3s stops. This is a
// precaution for flux. If k3s ever deleted flux's sync objects while
// the flux controllers ran, flux's finalizer would prune everything
// the repository applied, the fleet's own documents included. The
// janitor stops the controllers before it deletes flux's objects.
func (s *restartState) retractFeatureManifests(old, new *cluster.Cluster) {
	declared := map[string]bool{}
	for _, slug := range new.EnabledFeatures() {
		declared[slug] = true
	}
	for _, slug := range old.EnabledFeatures() {
		if declared[slug] {
			continue
		}
		manifests, err := featureManifestPaths(slug)
		if err != nil {
			continue
		}
		var files []string
		for _, manifest := range manifests {
			files = append(files, filepath.Base(manifest))
		}
		files = append(files, renderedFeatureManifests[slug]...)

		def := cluster.FeatureBySlug(slug)
		if def != nil && def.Teardown == cluster.TeardownJanitor {
			for _, file := range files {
				s.queuedRetractions = append(s.queuedRetractions, filepath.Join(k3sManifestsDir, file))
			}
			continue
		}
		for _, file := range files {
			if err := os.Remove(filepath.Join(k3sManifestsDir, file)); err == nil {
				fmt.Printf("liken: restart: removed %s, and the janitor deletes its workload\n", file)
			}
		}
	}
}

// removeQueuedRetractions deletes the files that
// retractFeatureManifests queued. The supervisor calls it after it
// stops k3s for a restart and before it starts k3s again.
func (s *restartState) removeQueuedRetractions() {
	for _, path := range s.queuedRetractions {
		if err := os.Remove(path); err == nil {
			fmt.Printf("liken: restart: removed %s while k3s is stopped, and the janitor deletes its objects\n", filepath.Base(path))
		}
	}
	s.queuedRetractions = nil
}

// The supervisor serializes address changes with staged restarts.
// Reuse the Cluster that the next child will read, even if the last
// restart has yet to report readiness.
func (s *restartState) readdress(conns []*connection) (bool, error) {
	oldIP, oldPort := nodeAddress(s.clusterDoc, s.conns)
	newIP, newPort := nodeAddress(s.clusterDoc, conns)
	changed := oldIP != newIP || oldPort != newPort
	// Without an explicit node IP, k3s chooses one at startup.
	if oldIP == "" && newIP == "" {
		changed = addressChanged(s.conns, conns)
	}
	// A failed write can truncate the settings file. Repair it even
	// when the next lease restores the address from before the failure.
	if (changed || s.networkWriteFailed) && anyAddressed(conns) {
		if _, err := s.writeBootConfig(s.clusterDoc, s.m, conns); err != nil {
			s.networkWriteFailed = true
			return true, err
		}
		s.networkWriteFailed = false
	}
	s.conns = conns
	return changed, nil
}

func addressChanged(old, next []*connection) bool {
	for _, c := range next {
		for _, prior := range old {
			if c.ifname == prior.ifname && c.addr.String() != prior.addr.String() {
				return true
			}
		}
	}
	return false
}
