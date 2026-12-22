package main

// reclaim.go applies a writeable volume's reclaim policy to the work
// tree on each node when its PersistentVolume is deleted. Delete
// removes the tree and Retain keeps it. The remote repository is never
// changed.
//
// csi-provisioner deletes a released PersistentVolume with the Delete
// policy after DeleteVolume returns. Each node plugin watches
// PersistentVolumes and removes its own tree when the watch reports the
// delete. A node plugin that was down at the delete removes the tree
// when it starts, because no PersistentVolume has that handle any more.
// A deleted PersistentVolume cannot be read, so the node copies the
// policy into a file in the volume's directory (reclaim_policy.go).
//
// A Retain tree stays until a person removes it or a new
// PersistentVolume with the same handle stages it. The next push of
// that volume sends any commit that the last unstage could not push.

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	corev1 "k8s.io/api/core/v1"
)

// isDirectoryName reports whether a volume handle is a single path
// element, so that it cannot point outside the store's volumes
// directory. The watch reads handles from every PersistentVolume of
// this driver, including ones a person wrote by hand.
func isDirectoryName(handle string) bool {
	return handle != "" && handle != "." && handle != ".." &&
		!strings.ContainsRune(handle, filepath.Separator)
}

// A checkout releases the repository lock before the node registers
// the volume. Keep its ref in use across that gap. Unstage and reclaim
// reserve the directory without fetching a ref.
type volumeOperation struct {
	ref     *attributes
	reclaim bool
	deleted *corev1.PersistentVolume
}

func (n *node) reserveVolume(id string, ref *attributes) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.pending[id] != nil {
		return false
	}
	n.pending[id] = &volumeOperation{ref: ref}
	return true
}

// queueReclaim saves a reclaim with the volume's operation, and with it
// the PersistentVolume that the watch reported as deleted. It returns
// true when no operation is in progress. The volume is then reserved,
// and the caller has to call releaseVolume, which runs the reclaim. When
// one is in progress, its own releaseVolume runs the reclaim, so even a
// failed stage checks for cleanup.
//
// When several deletes wait, one that keeps the tree wins over a Delete.
func (n *node) queueReclaim(id string, deleted *corev1.PersistentVolume) bool {
	if !isDirectoryName(id) {
		return false
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	op := n.pending[id]
	idle := op == nil
	if idle {
		op = &volumeOperation{}
		n.pending[id] = op
	}
	op.reclaim = true
	if deleted != nil && (op.deleted == nil || policyOf(op.deleted).removes()) {
		op.deleted = deleted
	}
	return idle
}

func (n *node) requestReclaim(ctx context.Context, id string) {
	if n.queueReclaim(id, nil) {
		n.releaseVolume(ctx, id)
	}
}

func (n *node) releaseVolume(ctx context.Context, id string) {
	n.mu.Lock()
	op := n.pending[id]
	op.ref = nil
	for op.reclaim {
		deleted := op.deleted
		op.reclaim, op.deleted = false, nil
		n.mu.Unlock()
		n.reclaim(ctx, id, deleted)
		n.mu.Lock()
	}
	delete(n.pending, id)
	n.mu.Unlock()
}

// reclaim removes the work tree of a volume when this node has not
// staged or published it, no PersistentVolume has its handle, and the
// recorded policy is Delete. The API server has to confirm that no
// PersistentVolume has the handle. When it does not, the tree stays and
// the next periodic sweep tries again. The caller reserves the volume,
// so no stage or publish of the handle can start between the answer and
// the removal. Unpushed commits are lost with the tree.
// The log line reports whether there were any, and whether the volume
// had moved to a side branch, whose commits are on the remote but not
// on the followed ref.
func (n *node) reclaim(ctx context.Context, id string, deleted *corev1.PersistentVolume) {
	// After a dropped connection, the watch reports a delete with its last
	// copy of the volume. That copy can be older than the policy file, so
	// its Delete is not recorded.
	if deleted != nil && !policyOf(deleted).removes() {
		n.recordReclaimPolicy(ctx, deleted)
	}
	work := n.store.tree(id)
	if n.demands.hasVolume(id) {
		// The policy of the volume that is left has to be on disk before
		// that volume goes too. A stage that got no answer from the API
		// server also left the tree with no policy.
		unknown := n.usesVolume(id) && n.store.recordedPolicy(id) == ""
		if work.exists() && (deleted != nil || unknown) {
			n.askPolicyAgain(ctx, id)
		}
		return
	}
	if n.usesVolume(id) || !n.store.policyRecord(id).removes() {
		return
	}
	unpushed := work.refCommit(ctx, "HEAD") != work.refCommit(ctx, pushedRef)
	diverged := work.divergedBranch(ctx)
	// Ask after the Git reads, because another PersistentVolume can take
	// the handle while they run.
	if !n.confirmedGone(ctx, id) {
		return
	}
	// The API server can create a PersistentVolume after it builds the
	// answer. The informer runs on another goroutine, so its store can
	// have that volume by now.
	if n.demands.hasVolume(id) {
		return
	}
	n.mu.Lock()
	queued := n.pending[id].reclaim
	n.mu.Unlock()
	// Read the policy last. The informer can record Retain and remove
	// the new volume from its index before its delete handler queues
	// another reclaim. A policy read before the lookup can miss both.
	if queued || !n.store.policyRecord(id).removes() {
		return
	}
	removed, err := n.store.takeOut(id)
	if err != nil {
		n.logger.WarnContext(ctx, "The work tree was not removed", "volume", id, "error", err)
		return
	}
	n.logger.InfoContext(ctx, "Removed the work tree", "volume", id,
		"reason", "its PersistentVolume was deleted with the Delete reclaim policy",
		"unpushed", unpushed, "diverged", diverged)
	if err := os.RemoveAll(removed); err != nil {
		n.logger.WarnContext(ctx, "The files of the removed work tree were not deleted, and the next sweep retries",
			"volume", id, "directory", filepath.Base(removed), "error", err)
	}
	// The tree may have been the last user of its bare repository, so
	// sweep now instead of at the next periodic sweep.
	n.sweepStore(ctx)
}

// confirmedGone reports whether the API server answers that no
// PersistentVolume has the handle.
func (n *node) confirmedGone(ctx context.Context, id string) bool {
	current, err := n.recordCurrentPolicies(ctx, id)
	if err != nil {
		n.logger.WarnContext(ctx, "Could not confirm that the PersistentVolume is gone, so the work tree was kept and the next sweep retries",
			"volume", id, "error", err)
	}
	return err == nil && current == 0
}

// reclaimAll runs reclaim on every volume directory in the store. The
// first run removes the trees whose PersistentVolumes were deleted while
// the node plugin was down. Each periodic sweep runs it again for a tree
// that an earlier reclaim kept because the API server did not answer,
// since no event reports that the API server is back.
func (n *node) reclaimAll(ctx context.Context) {
	entries, err := os.ReadDir(filepath.Join(n.store.root, "volumes"))
	if err != nil {
		return
	}
	for _, entry := range entries {
		n.requestReclaim(ctx, entry.Name())
	}
}

// usesVolume reports whether this node has staged or published the volume.
func (n *node) usesVolume(id string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	_, staged := n.staged[id]
	_, published := n.volumes[id]
	return staged || published
}
