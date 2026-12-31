package main

// What the keys of a screen may do for a song in layers, and at the mixer.
//
// The Songs are in the namespace of the Recorder, so a RoleBinding there gives
// the access to them. A Mixer belongs to the cluster, so one ClusterRole has the names of
// the Mixers that the screens may mute, and the operator writes the names and the accounts.
// So a screen can also mute the Mixers of another such Recorder, and no others.

import (
	"errors"
	"fmt"
	"slices"

	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/equality"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/recording-operator/recording"
	"github.com/liken-sh/liken/studio-operator/studio"
)

const (
	// layersRole is the ClusterRole in deploy/rbac.yaml for the Songs.
	layersRole = "recorder-layers"

	// muteRole is the ClusterRole there for the Mixers, and also the
	// ClusterRoleBinding of it.
	muteRole = "recorder-mute"
)

func layersAccessName(r *recording.Recorder) string {
	const suffix = "-layers"
	return shorten(r.Metadata.Name, maxChildName-len(suffix)) + suffix
}

func newLayersBinding(r *recording.Recorder) *roleBinding {
	object := &roleBinding{}
	object.APIVersion, object.Kind, object.ObjectMeta = rbacv1.SchemeGroupVersion.String(), "RoleBinding", screenMeta(r)
	object.Name = layersAccessName(r)
	object.RoleRef = rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: layersRole}
	object.Subjects = []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: screenName(r), Namespace: r.Metadata.Namespace}}
	return object
}

// ensureLayersAccess returns why the keys can't write a Song, or nil when they
// can or when the answer is on its way.
func (o *operator) ensureLayersAccess(r *recording.Recorder) (*waiting, error) {
	switch {
	case o.watched.songs.View().Absent:
		return &waiting{reasonSongKindMissing, "The cluster has no Song kind, so nobody can record a song in layers. Apply the operator's manifests of this release"}, nil
	case o.watched.refusedSongs.Load() && !o.watched.songs.Synced():
		return &waiting{reasonAccessMissing, "The operator may not read Songs, so nobody can record a song in layers. Apply the operator's manifests of this release"}, nil
	case !o.hasAccount(r, screenName(r)):
		return &waiting{reasonScreenStarting, fmt.Sprintf("The screen has no ServiceAccount %s of its own yet, so its keys can't record a song in layers. The %s condition says why", screenName(r), conditionScreenReady)}, nil
	}
	return ensureOwned(o.roleBindings, r, newLayersBinding(r))
}

func (o *operator) removeLayersAccess(r *recording.Recorder) error {
	if err := removeOwned(o.roleBindings, r, layersAccessName(r)); err != nil {
		return fmt.Errorf("removing the access to the Songs: %w", err)
	}
	return nil
}

// muteRules returns the rules that let their holder mute these Mixers.
//
// The verb patch without update is what studio-operator's admission policy looks
// for: such a client can change only status.commands. A rule without
// resourceNames would be about every Mixer, so there is no rule without a name.
// The rule for reading has no names, because control watches all Mixers at once.
func muteRules(mixers []string) []rbacv1.PolicyRule {
	if len(mixers) == 0 {
		return nil
	}
	return []rbacv1.PolicyRule{
		{APIGroups: []string{studio.APIGroup}, Resources: []string{"mixers"}, Verbs: []string{"get", "list", "watch"}},
		{APIGroups: []string{studio.APIGroup}, Resources: []string{"mixers/status"}, ResourceNames: mixers, Verbs: []string{"get", "patch"}},
	}
}

// muteAccess is what a pass learned about the role and the binding. missing says
// why no key can mute an input, and is nil when they can or when the answer is
// still on its way.
type muteAccess struct{ missing *waiting }

// settleMuteAccess lets the screens whose keys mute inputs mute the Mixers of their
// Studios, and takes away every other access.
func (o *operator) settleMuteAccess(recorders []recording.Recorder, c *cluster) (muteAccess, error) {
	// Ask before the stores are read. The answer can arrive between the two,
	// and an object that is there would then look like a missing one.
	answered := o.watched.refusedMutes.Load() || o.watched.muteRole.Synced() && o.watched.muteBinding.Synced()
	role, binding := heldAlone[clusterRole](o.watched.muteRole), heldAlone[clusterRoleBinding](o.watched.muteBinding)
	screens := o.screensThat(recorders, recording.RecorderSpec.MutesInputs)
	var mixers []string
	for _, each := range screens {
		for _, entry := range c.studios[each.Metadata.Namespace+"/"+each.Spec.Studio].Spec.Sources {
			if entry.Mixer != "" {
				mixers = append(mixers, entry.Mixer)
			}
		}
	}
	slices.Sort(mixers)
	err := errors.Join(o.setRules(role, muteRules(slices.Compact(mixers))), o.bindScreens(binding, screens))
	var refused *refusedWrite
	switch {
	case errors.As(err, &refused):
		return muteAccess{&waiting{reasonAccessMissing, refused.Error() + ". Apply the operator's manifests of this release"}}, err
	case apiclient.Stale(err):
		return muteAccess{}, nil
	case err != nil || !answered || role != nil && binding != nil:
		return muteAccess{}, err
	}
	return muteAccess{&waiting{reasonAccessMissing, fmt.Sprintf("the operator finds no ClusterRole and ClusterRoleBinding named %s. Apply the operator's manifests of this release", muteRole)}}, nil
}

// setRules does nothing without a role.
func (o *operator) setRules(held *clusterRole, rules []rbacv1.PolicyRule) error {
	if held == nil || equality.Semantic.DeepEqual(held.Rules, rules) {
		return nil
	}
	held.APIVersion, held.Kind, held.Rules = rbacv1.SchemeGroupVersion.String(), "ClusterRole", rules
	return o.replaceShared(rbacPath+"clusterroles/"+held.Name, "ClusterRole "+held.Name, held)
}
