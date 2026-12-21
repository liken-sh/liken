package main

// One interface records one session at a time, and the oldest snapshot
// has it. A claim can't enforce that alone. Kubernetes releases a claim's
// device when no pod uses the claim, which happens each time the operator
// replaces a recorder's pod. Without this rule, a Recording that waits
// for the interface could then take it from the session in progress.
//
// The rule covers every namespace, because a Source belongs to the
// cluster. The recorder's claim always takes the whole device, even when
// the Source's spec.sharedClaims lets other claims share it.

import (
	"cmp"
	"fmt"

	"github.com/liken-sh/liken/recording-operator/recording"
)

// earlier reports whether a's snapshot comes before b's. The UID decides
// between two of the same moment, so two Recordings never wait for each
// other.
func earlier(a, b *recording.Recording) bool {
	return cmp.Or(a.Status.Snapshot.TakenAt.Compare(b.Status.Snapshot.TakenAt), cmp.Compare(a.Metadata.UID, b.Metadata.UID)) < 0
}

// holder returns why another Recording has the interface of this one, and
// nil when none does. An armed Recording holds its interface even while
// the interface is unplugged. After it ends, it holds the interface until
// its pod is gone.
func (o *operator) holder(r *recording.Recording, c *cluster) (*waiting, error) {
	for index := range c.recordings {
		other := &c.recordings[index]
		if other.Metadata.UID == r.Metadata.UID || other.Status.Snapshot == nil ||
			other.Status.Snapshot.Source != r.Status.Snapshot.Source || !earlier(other, r) {
			continue
		}
		name := other.Metadata.Namespace + "/" + other.Metadata.Name
		if other.Active() {
			return &waiting{reasonSourceHeldByRecording, fmt.Sprintf("The Recording %s has the Source %s until it ends. To end it, set its spec.armed to false",
				name, r.Status.Snapshot.Source)}, nil
		}
		running, err := o.pods.get(other.Metadata.Namespace, childName(other, componentRecorder))
		if err != nil {
			return nil, fmt.Errorf("reading the recorder's pod of the Recording %s: %w", name, err)
		}
		if running != nil && belongs(running.ObjectMeta, other) {
			return &waiting{reasonSourceHeldByRecording, fmt.Sprintf("The Recording %s has ended, and its pod %s still has the Source %s until it stops",
				name, running.Name, r.Status.Snapshot.Source)}, nil
		}
	}
	return nil, nil
}
