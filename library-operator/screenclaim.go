package main

// The claim a screen holds. Every screen in a namespace with one Catalog has
// an art claim of its own, sized and classed by the screens block of that
// Catalog, so a screen that restarts draws the wall from art it already scaled.
// On a node-local class, a screen the scheduler cannot place where its volume
// is loses the pod and the claim, and the next pass creates them again.

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
)

// The claim the screen's scaled art is on, derived from the screen pod's name,
// so every pass names the same claim and the operator keeps no record of it.
func screenArtClaimName(player string) string {
	return screenPodName(player) + "-art"
}

// The two marks a screen's claim carries, which are two of the three
// guards on every delete the operator sends for a claim.
func screenClaimLabels(player string) map[string]string {
	return map[string]string{
		scannerLabelKey: screenLabelValue,
		playerLabelKey:  player,
	}
}

// buildScreenClaim builds a screen's art claim. It asks for
// ReadWriteOnce, and standClaim writes ReadWriteMany in its place on a
// per-node class. It is classed by spec.screens.storageClassName, and on
// a node-local class that puts the claim on the machine that holds the
// display. It is owned by the Player as the pod is. An empty
// StorageClassName is omitted, so the cluster's default binds it.
func buildScreenClaim(player *Player, catalog *NamespaceCatalog) *PersistentVolumeClaim {
	return &PersistentVolumeClaim{
		APIVersion: claimAPIVersion,
		Kind:       "PersistentVolumeClaim",
		Metadata: ObjectMeta{
			Name:            screenArtClaimName(player.Metadata.Name),
			Namespace:       player.Metadata.Namespace,
			Labels:          screenClaimLabels(player.Metadata.Name),
			OwnerReferences: []OwnerReference{playerOwner(player)},
		},
		Spec: PersistentVolumeClaimSpec{
			AccessModes: []string{accessModeReadWriteOnce},
			Resources: VolumeResourceRequirements{
				Requests: map[string]string{"storage": artCacheSize(catalog)},
			},
			StorageClassName: catalog.Spec.Screens.StorageClassName,
		},
	}
}

// standScreenClaim creates the claim before the pod, because a pod that
// named a claim nothing had created would stay Pending until the next pass. It
// answers the size of the volume. Nothing resizes a claim, so a claim that
// exists can have another size than the Catalog states now.
func (o *operator) standScreenClaim(ctx context.Context, player *Player, catalog *NamespaceCatalog) (string, error) {
	wanted := buildScreenClaim(player, catalog)
	size := wanted.Spec.Resources.Requests["storage"]
	live, err := o.readClaim(ctx, wanted.Metadata.Namespace, wanted.Metadata.Name)
	switch {
	case errors.Is(err, apiclient.ErrNotFound):
		return size, o.standClaim(ctx, wanted)
	case err != nil:
		return "", err
	}
	return cmp.Or(live.Status.Capacity["storage"], live.Spec.Resources.Requests["storage"], size), nil
}

// How long a screen pod may carry PodScheduled False before the
// operator takes its claim away.
const unschedulableGrace = 5 * time.Minute

// Whether the scheduler has refused this pod for longer than the
// grace. The verdict is the API server's own lastTransitionTime, so a
// restarted operator holds the verdict the one before it held, and no pass
// keeps a timer. A condition with no time is no verdict yet.
func unschedulablePastGrace(pod *Pod, now time.Time) bool {
	for _, condition := range pod.Status.Conditions {
		if condition.Type != podScheduled || condition.Status != conditionIsFalse {
			continue
		}
		return !condition.LastTransitionTime.IsZero() &&
			now.Sub(condition.LastTransitionTime) > unschedulableGrace
	}
	return false
}

// The three guards on the delete: the claim's name is the derived
// art claim name, it carries the screen name label and the player label,
// and its controller ownerReference names the Player with the UID this pass
// read. A Library's media claim matches none of the three.
func claimBelongsToScreen(claim *PersistentVolumeClaim, player *Player, name string) bool {
	labels := claim.Metadata.Labels
	return claim.Metadata.Name == name &&
		labels[scannerLabelKey] == screenLabelValue &&
		labels[playerLabelKey] == player.Metadata.Name &&
		slices.Contains(claim.Metadata.OwnerReferences, playerOwner(player))
}

// The whole verdict on the claim of a screen: the three guards, and
// Bound. Bound is the loop guard: a claim that never binds must leave
// the recovery quiet, or every pass would delete and create it again.
func screenClaimIsRecoverable(claim *PersistentVolumeClaim, player *Player, name string) bool {
	return claim.Status.Phase == claimBound && claimBelongsToScreen(claim, player, name)
}

// A node-local volume binds to the node the pod first landed on, so a
// screen whose display moved is unschedulable for good. Past the grace,
// on a Bound art claim of this Player's own, the operator deletes
// the pod and the claim, and the next pass creates both on the new node.
//
// A claim on a per-node class pins no pod, so the recovery never fires
// for one. The scheduler refused that pod for another reason, and
// deleting the claim would fix nothing.
func (o *operator) recoverUnschedulableScreen(ctx context.Context, player *Player, pod *Pod, now time.Time) (bool, error) {
	if pod == nil || !unschedulablePastGrace(pod, now) {
		return false, nil
	}
	namespace, name := player.Metadata.Namespace, screenArtClaimName(player.Metadata.Name)

	claim, err := GetPersistentVolumeClaim(ctx, o.client, namespace, name)
	if errors.Is(err, apiclient.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !screenClaimIsRecoverable(claim, player, name) {
		return false, nil
	}
	perNode, err := o.classIsPerNode(ctx, claim.Spec.StorageClassName)
	if err != nil || perNode {
		return false, err
	}
	if err := DeletePod(ctx, o.client, namespace, pod.Metadata.Name); err != nil {
		return false, err
	}
	o.forgetPod(namespace, pod.Metadata.Name)
	if err := DeletePersistentVolumeClaim(ctx, o.client, namespace, name); err != nil {
		return true, err
	}
	o.forgetClaim(namespace, name)
	return true, nil
}
