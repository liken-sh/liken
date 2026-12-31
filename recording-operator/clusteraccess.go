package main

// The access of the screens, the tuners, and the chord finders to objects of the cluster. A
// RoleBinding in the Recorder's namespace can't give it. An object for each Recorder would stay
// behind when somebody deletes the Recorder, because an object of a
// namespace can't own one of the cluster. So deploy/rbac.yaml has one
// ClusterRoleBinding for each kind of access, and the operator writes its
// subjects.

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"

	rbacv1 "k8s.io/api/rbac/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/recording-operator/recording"
)

const rbacPath = "/apis/rbac.authorization.k8s.io/v1/"

// heldAlone returns the object of a watch that selects one name. It returns
// nil while the cluster has no such object, as after an update of the
// operator without its other manifests.
func heldAlone[T any](watch *informer.Collection) *T {
	held := informer.CachedList[T](watch.View())
	if len(held) == 0 {
		return nil
	}
	return &held[0]
}

// screensThat returns the Recorders whose screen needs an access.
func (o *operator) screensThat(recorders []recording.Recorder, need func(recording.RecorderSpec) bool) []*recording.Recorder {
	return o.withAccount(recorders, screenName, need)
}

// withAccount returns the Recorders with a need for an access that have the
// account for it. named returns the account's name.
//
// Only a Recorder that owns the account is in the list. Somebody else can have
// made one with the same name, and ensureOwned refuses that one. The watch of a
// new account starts the pass that adds it.
func (o *operator) withAccount(recorders []recording.Recorder, named func(*recording.Recorder) string, need func(recording.RecorderSpec) bool) []*recording.Recorder {
	var owners []*recording.Recorder
	for index := range recorders {
		each := &recorders[index]
		if need(each.Spec) && each.Metadata.DeletionTimestamp == nil && o.hasAccount(each, named(each)) {
			owners = append(owners, each)
		}
	}
	return owners
}

// hasAccount reports whether the account with this name is the one that the
// operator made for this Recorder.
func (o *operator) hasAccount(r *recording.Recorder, name string) bool {
	return slices.ContainsFunc(informer.CachedList[serviceAccount](o.watched.serviceAccounts.View()), func(each serviceAccount) bool {
		return each.Namespace == r.Metadata.Namespace && each.Name == name && ownedBy(&each, r.Metadata.UID)
	})
}

// bindScreens makes the accounts of these screens the subjects of a binding.
func (o *operator) bindScreens(held *clusterRoleBinding, screens []*recording.Recorder) error {
	var subjects []rbacv1.Subject
	for _, each := range screens {
		subjects = append(subjects, accountOf(each, screenName))
	}
	return o.bind(held, subjects)
}

func accountOf(r *recording.Recorder, named func(*recording.Recorder) string) rbacv1.Subject {
	return rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: named(r), Namespace: r.Metadata.Namespace}
}

// bind makes these accounts the subjects of a binding. It does nothing without a binding.
func (o *operator) bind(held *clusterRoleBinding, subjects []rbacv1.Subject) error {
	slices.SortFunc(subjects, func(a, b rbacv1.Subject) int {
		return cmp.Or(cmp.Compare(a.Namespace, b.Namespace), cmp.Compare(a.Name, b.Name))
	})
	if held == nil || slices.Equal(held.Subjects, subjects) {
		return nil
	}
	held.APIVersion, held.Kind, held.Subjects = rbacv1.SchemeGroupVersion.String(), "ClusterRoleBinding", subjects
	return o.replaceShared(rbacPath+"clusterrolebindings/"+held.Name, "ClusterRoleBinding "+held.Name, held)
}

// refusedWrite is an answer that proves that an object stayed as it was.
type refusedWrite struct{ refusedCreate }

// replaceShared sends the whole object. After a conflict or a deletion, which
// apiclient.Stale reports, the watch brings the new version and the next pass.
func (o *operator) replaceShared(path, object string, held any) error {
	body, err := json.Marshal(held)
	if err != nil {
		return err
	}
	status := 0
	err = o.client.WithObserver(func(outcome apiclient.Outcome) { status = outcome.Status }).
		RequestJSON(http.MethodPut, path, body, nil)
	switch {
	case err == nil || apiclient.Stale(err):
		return err
	case refuses(status):
		return &refusedWrite{refusedCreate{object: object, err: err}}
	}
	return fmt.Errorf("writing the %s: %w", object, err)
}
