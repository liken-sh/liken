package main

// The permission of a screen's pod to change its own Recorder, for the keys of
// the parts of a song. RBAC can't limit a patch to one field, but it can to one
// object by its name. So the permission isn't in the ClusterRole that all
// screens share. Each Recorder that plays along has a Role and a RoleBinding.

import (
	"fmt"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/recording-operator/recording"
)

func partsAccessName(r *recording.Recorder) string {
	const suffix = "-parts"
	return shorten(r.Metadata.Name, maxChildName-len(suffix)) + suffix
}

func partsAccessMeta(r *recording.Recorder) metav1.ObjectMeta {
	meta := screenMeta(r)
	meta.Name = partsAccessName(r)
	return meta
}

func newPartsRole(r *recording.Recorder) *role {
	object := &role{}
	object.APIVersion, object.Kind, object.ObjectMeta = rbacv1.SchemeGroupVersion.String(), "Role", partsAccessMeta(r)
	object.Rules = []rbacv1.PolicyRule{{
		APIGroups: []string{recording.APIGroup}, Resources: []string{"recorders"}, ResourceNames: []string{r.Metadata.Name}, Verbs: []string{"patch"},
	}}
	return object
}

func newPartsBinding(r *recording.Recorder) *roleBinding {
	object := &roleBinding{}
	object.APIVersion, object.Kind, object.ObjectMeta = rbacv1.SchemeGroupVersion.String(), "RoleBinding", partsAccessMeta(r)
	object.RoleRef = rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: partsAccessName(r)}
	object.Subjects = []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: screenName(r), Namespace: r.Metadata.Namespace}}
	return object
}

// ensurePartsAccess returns why the keys can't work, or nil when they can or
// when the answer is on its way.
func (o *operator) ensurePartsAccess(r *recording.Recorder) (*waiting, error) {
	if !o.watched.roles.Synced() {
		if o.watched.refusedRoles.Load() {
			return &waiting{reasonAccessMissing, "The operator may not read Roles, so the keys on the screen can't change the parts. Apply the operator's manifests of this release"}, nil
		}
		return nil, nil
	}
	if !o.hasAccount(r, screenName(r)) {
		return &waiting{reasonScreenStarting, fmt.Sprintf("The screen has no ServiceAccount %s of its own yet, so its keys can't change the parts. The %s condition says why", screenName(r), conditionScreenReady)}, nil
	}
	if taken, err := ensureOwned(o.roles, r, newPartsRole(r)); taken != nil || err != nil {
		return taken, err
	}
	return ensureOwned(o.roleBindings, r, newPartsBinding(r))
}

func (o *operator) removePartsAccess(r *recording.Recorder) error {
	if err := removeOwned(o.roleBindings, r, partsAccessName(r)); err != nil {
		return fmt.Errorf("removing the access of the keys: %w", err)
	}
	if !o.watched.roles.Synced() {
		// An operator with the manifests of an earlier release has made none.
		return nil
	}
	if err := removeOwned(o.roles, r, partsAccessName(r)); err != nil {
		return fmt.Errorf("removing the access of the keys: %w", err)
	}
	return nil
}
