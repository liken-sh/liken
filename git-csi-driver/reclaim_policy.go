package main

// reclaim_policy.go keeps the reclaim policy of each work tree's
// PersistentVolume in a file beside the tree, because a deleted
// PersistentVolume cannot be read any more.
//
// More than one PersistentVolume can have the same handle, at the same
// time or one after another, and the watch can report them late. So the
// file also names the PersistentVolume that the policy came from. A
// Delete that is not that volume's own would remove a tree that another
// volume wrote, with its unpushed commits. These rules keep the tree
// when in doubt:
//
//   - A stage hands the tree to the volume that the API server reports,
//     with that volume's policy. This is the only way that a Delete
//     replaces the Retain of another volume.
//   - An event of the watch records any other policy than Delete, and
//     names its volume only when that volume staged the tree. An update
//     records Delete only for the volume that the file names, and a
//     delete event never records it.
//   - When a stage got no answer, the node asks again while the tree is
//     staged. After the unstage, it cannot tell whose tree it is.
//   - A tree with no policy file is kept.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
)

// policyFileName is the file in a volume's directory that holds the
// reclaim policy of the volume's PersistentVolume.
const policyFileName = "reclaim-policy"

// policyRecord is the content of a policy file: the policy on the first
// line, and the PersistentVolume on the second. Earlier versions of the
// driver wrote only the first line.
type policyRecord struct {
	policy corev1.PersistentVolumeReclaimPolicy
	volume string
}

// severalVolumes takes the place of a name when the node cannot tell
// which PersistentVolume staged the tree. No PersistentVolume has this
// name in a record, so only a later stage can record Delete.
const severalVolumes = "several"

// policyOf names the PersistentVolume by its name and its UID, because a
// new one can have the name of a deleted one.
func policyOf(pv *corev1.PersistentVolume) policyRecord {
	return policyRecord{pv.Spec.PersistentVolumeReclaimPolicy, pv.Name + "/" + string(pv.UID)}
}

func (r policyRecord) removes() bool {
	return r.policy == corev1.PersistentVolumeReclaimDelete
}

func (s *store) policyFile(id string) string {
	return filepath.Join(s.volumeDir(id), policyFileName)
}

// policyRecord returns the content of the volume's policy file, or an
// empty record when there is no file.
func (s *store) policyRecord(id string) policyRecord {
	content, err := os.ReadFile(s.policyFile(id))
	if err != nil {
		return policyRecord{}
	}
	policy, volume, _ := strings.Cut(string(content), "\n")
	return policyRecord{corev1.PersistentVolumeReclaimPolicy(policy), trimLine(volume)}
}

// recordedPolicy returns the policy in the volume's policy file, or an
// empty policy when there is no file. reclaim removes a tree only for
// Delete, so a tree with no policy file is kept.
func (s *store) recordedPolicy(id string) corev1.PersistentVolumeReclaimPolicy {
	return s.policyRecord(id).policy
}

// recordReclaimPolicy records the policy of a PersistentVolume that the
// watch reported, under the rules at the top of this file. It skips a
// Delete while another PersistentVolume has the handle too, because that
// one can have Retain.
func (n *node) recordReclaimPolicy(ctx context.Context, pv *corev1.PersistentVolume) {
	source := pv.Spec.CSI
	if source == nil || source.Driver != driverName || !isDirectoryName(source.VolumeHandle) {
		return
	}
	id, next := source.VolumeHandle, policyOf(pv)
	n.policyMu.Lock()
	defer n.policyMu.Unlock()
	previous := n.store.policyRecord(id)
	if next.removes() && (previous.volume != next.volume || n.demands.sharedHandle(id)) {
		return
	}
	// The file keeps the volume it names when the policy is the same,
	// because only a stage hands the tree to another volume. A file from
	// an earlier version of the driver gets the name.
	if previous.policy == next.policy && previous.volume != "" {
		return
	}
	// The policy keeps the tree, whichever volume it came from. But the
	// file names that volume only when it staged the tree, because a
	// later Delete of the volume it names removes the tree. A file from
	// an earlier version of the driver does not tell, so it gets the name.
	earlierVersion := previous.policy != "" && previous.volume == ""
	staged := n.usesVolume(id) && !n.demands.sharedHandle(id)
	if previous.volume != next.volume && !earlierVersion && !staged {
		next.volume = severalVolumes
	}
	n.writePolicy(ctx, id, next)
}

// writePolicy writes the policy file when this node has a work tree for
// the handle. The caller holds policyMu.
func (n *node) writePolicy(ctx context.Context, id string, next policyRecord) {
	// A damaged index prevents a checkout, but a later Retain must
	// still supersede a Delete policy recorded before the damage.
	previous := n.store.policyRecord(id)
	work := n.store.tree(id)
	if previous.policy == "" && !work.exists() {
		// A failed first checkout can still hold a whole repository
		// through its alternates file.
		if info, err := os.Lstat(work.initialTree()); err != nil || !info.IsDir() {
			return
		}
	}
	if previous == next {
		return
	}
	content := string(next.policy) + "\n" + next.volume + "\n"
	if err := os.WriteFile(n.store.policyFile(id), []byte(content), 0o600); err != nil {
		// An absent policy keeps the tree. Discard a stale Delete
		// if writing Retain failed, including on a read-only file.
		if previous.removes() {
			err = errors.Join(err, os.Remove(n.store.policyFile(id)))
		}
		n.logger.WarnContext(ctx, "The reclaim policy file was not written",
			"volume", id, "policy", next.policy, "error", err)
		return
	}
	n.logger.InfoContext(ctx, "Recorded the reclaim policy", "volume", id, "policy", next.policy)
}

// stagePolicyTimeout limits how long a stage waits for the API server.
// The pod cannot start until the stage ends, and a stage without an
// answer only means that the node keeps the tree.
const stagePolicyTimeout = 5 * time.Second

const policyUnread = "Could not read the reclaim policy of the volume, so the node keeps its work tree"

// stagePolicy is the policy that a stage records when its checkout ends.
type stagePolicy struct {
	before policyRecord
	// next is empty when the API server did not name the volume.
	next policyRecord
}

// askStagePolicy asks the API server which PersistentVolume the kubelet
// is staging, because the watch can still have an earlier one with the
// same handle. It asks before the checkout, when the PersistentVolume is
// most likely to exist, because a checkout can take minutes.
func (n *node) askStagePolicy(ctx context.Context, id string) stagePolicy {
	asked := stagePolicy{before: n.store.policyRecord(id)}
	ctx, cancel := context.WithTimeout(ctx, stagePolicyTimeout)
	defer cancel()
	current, err := n.demands.currentVolumes(ctx, id)
	if err != nil {
		n.logger.WarnContext(ctx, policyUnread, "volume", id, "error", err)
		return asked
	}
	if len(current) == 1 {
		asked.next = policyOf(current[0])
		return asked
	}
	for _, pv := range current {
		if record := policyOf(pv); !record.removes() {
			asked.next = policyRecord{record.policy, severalVolumes}
		}
	}
	return asked
}

// recordStagePolicy replaces the policy of the tree's earlier volume
// with the policy that askStagePolicy read, and deletes the file when
// there is none. A stage that failed did not hand over the tree, so it
// records a policy only for a tree that has none.
func (n *node) recordStagePolicy(ctx context.Context, id string, asked stagePolicy, staged bool) {
	n.policyMu.Lock()
	recorded := n.store.policyRecord(id)
	switch {
	case !staged && recorded.policy != "":
	case recorded != asked.before && !recorded.removes():
		// The watch recorded this policy during the checkout, so it is
		// newer than the answer.
	case asked.next.policy == "":
		if err := os.Remove(n.store.policyFile(id)); err != nil && !absent(err) {
			n.logger.WarnContext(ctx, "The reclaim policy file of an earlier volume was not deleted",
				"volume", id, "error", err)
		}
	default:
		n.writePolicy(ctx, id, asked.next)
	}
	n.policyMu.Unlock()

	// During the first checkout there is no tree yet, so the watch could
	// not record a change to Retain.
	if pv, found := n.demands.cachedVolume(id); found {
		if cached := policyOf(pv); cached.volume == asked.next.volume && !cached.removes() {
			n.recordReclaimPolicy(ctx, pv)
		}
	}
}

// recordCurrentPolicies asks the API server for the PersistentVolumes
// with the handle, records their policies, and returns how many there
// are. The watch can miss the whole life of a PersistentVolume, and a
// later reclaim must not then act on the Delete of an earlier one.
//
// It records Delete only for the one volume that is left. The file has
// to name that volume, or there is no file and the tree is staged. After
// the unstage, the volume that is left can be one that never staged the
// tree. The file must also not change during the request, because the
// answer can be older than a Retain that the watch recorded meanwhile.
func (n *node) recordCurrentPolicies(ctx context.Context, id string) (int, error) {
	before := n.store.policyRecord(id)
	current, err := n.demands.currentVolumes(ctx, id)
	if err != nil {
		return 0, err
	}
	for _, pv := range current {
		next := policyOf(pv)
		owner := before.volume == next.volume || before.policy == "" && n.usesVolume(id)
		if !next.removes() {
			n.recordReclaimPolicy(ctx, pv)
		} else if len(current) == 1 && owner {
			n.policyMu.Lock()
			if n.store.policyRecord(id) == before {
				n.writePolicy(ctx, id, next)
			}
			n.policyMu.Unlock()
		}
	}
	return len(current), nil
}

// askPolicyAgain records the policy of a tree that stays for now. It
// waits only as long as a stage does, because the handle is reserved
// meanwhile, and without an answer the node keeps the tree.
func (n *node) askPolicyAgain(ctx context.Context, id string) {
	ctx, cancel := context.WithTimeout(ctx, stagePolicyTimeout)
	defer cancel()
	if _, err := n.recordCurrentPolicies(ctx, id); err != nil {
		n.logger.WarnContext(ctx, policyUnread, "volume", id, "error", err)
	}
}

// logPolicies logs each policy that an earlier run of the driver
// recorded. A person who changed a policy to Retain looks for it in this
// log, and the log of a new pod starts empty. It runs before the watch,
// so that the last line of a volume always has its newest policy.
func (n *node) logPolicies(ctx context.Context) {
	// resume has already logged a store that cannot be read.
	ids, _ := n.store.volumeIDs()
	for _, id := range ids {
		if policy := n.store.recordedPolicy(id); policy != "" {
			n.logger.InfoContext(ctx, "Recorded the reclaim policy in an earlier run", "volume", id, "policy", policy)
		}
	}
}
