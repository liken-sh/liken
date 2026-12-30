package main

// The permission of a screen's pod to write what the keys of the clock change: its
// own Recorder, and the Sequencers that follow its clock. RBAC can't limit a patch
// to some fields, but it can to some objects by their names. So each Recorder with
// a screen and a clock has a Role of its own, and the operator keeps the names in
// it current.
//
// Without this access everything else on the page works, and a key says why it
// didn't.

import (
	"errors"
	"fmt"
	"reflect"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// clockAccess is the key of this access in what the operator remembers about
// refused writes.
const clockAccess = "ClockKeys"

func clockAccessKey(r *recording.Recorder) string { return r.Metadata.UID + "-clock-keys" }

func clockAccessName(r *recording.Recorder) string {
	const suffix = "-clock-keys"
	return shorten(r.Metadata.Name, maxChildName-len(suffix)) + suffix
}

func clockAccessMeta(r *recording.Recorder) metav1.ObjectMeta {
	meta := screenMeta(r)
	meta.Name = clockAccessName(r)
	return meta
}

func newClockRole(r *recording.Recorder, sequencers []sequencer) *role {
	object := &role{}
	object.APIVersion, object.Kind, object.ObjectMeta = rbacv1.SchemeGroupVersion.String(), "Role", clockAccessMeta(r)
	object.Rules = []rbacv1.PolicyRule{
		{APIGroups: []string{recording.APIGroup}, Resources: []string{"recorders"}, ResourceNames: []string{r.Metadata.Name}, Verbs: []string{"patch"}},
		{APIGroups: []string{sequencersGroup}, Resources: []string{"sequencers"}, Verbs: []string{"list", "watch"}},
	}
	var names []string
	for _, each := range sequencers {
		names = append(names, each.Metadata.Name)
	}
	// A rule without names would be about every Sequencer.
	if len(names) > 0 {
		object.Rules = append(object.Rules, rbacv1.PolicyRule{APIGroups: []string{sequencersGroup}, Resources: []string{"sequencers"}, ResourceNames: names, Verbs: []string{"patch"}})
	}
	return object
}

func newClockBinding(r *recording.Recorder) *roleBinding {
	object := &roleBinding{}
	object.APIVersion, object.Kind, object.ObjectMeta = rbacv1.SchemeGroupVersion.String(), "RoleBinding", clockAccessMeta(r)
	object.RoleRef = rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: clockAccessName(r)}
	object.Subjects = []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: screenName(r), Namespace: r.Metadata.Namespace}}
	return object
}

// sequencerMark is what of a Sequencer a pass depends on: the access here, and with
// its port the notes of a session and of the live view.
func sequencerMark(s sequencer) string {
	return fmt.Sprint(s.Metadata.UID, s.Spec.Clock, s.Status.Node, s.Status.Port, s.lacksCable(), s.starts(), s.Metadata.DeletionTimestamp != nil)
}

// settleClockAccess keeps the access while the Recorder has a screen and a clock.
func (o *operator) settleClockAccess(r *recording.Recorder) error {
	if r.Metadata.DeletionTimestamp != nil || !o.watched.roles.Synced() {
		return nil
	}
	clock := r.Spec.SendsClock()
	if clock == nil || r.Spec.Screen == nil {
		if err := removeOwned(o.roleBindings, r, clockAccessName(r)); err != nil {
			return fmt.Errorf("removing the access to the clock: %w", err)
		}
		if err := removeOwned(o.roles, r, clockAccessName(r)); err != nil {
			return fmt.Errorf("removing the access to the clock: %w", err)
		}
		return nil
	}
	// The names stay as they are until somebody knows them.
	if !o.hasAccount(r, screenName(r)) || !o.watched.sequencers.Synced() || o.refusedLately(clockAccessKey(r), clockAccess) {
		return nil
	}
	taken, err := o.whileNotRefused(clockAccessKey(r), clockAccess, func() (*waiting, error) { return o.ensureClockAccess(r, clock) })
	if taken != nil {
		o.log("the keys of the Recorder %s/%s can't change the clock: %s", r.Metadata.Namespace, r.Metadata.Name, taken.message)
	}
	return err
}

func (o *operator) ensureClockAccess(r *recording.Recorder, clock *recording.Clock) (*waiting, error) {
	followers := followersOf(clock.Name, r.Metadata.Namespace, informer.CachedList[sequencer](o.watched.sequencers.View()))
	wanted := newClockRole(r, followers)
	if taken, err := ensureOwned(o.roles, r, wanted); taken != nil || err != nil {
		return taken, err
	}
	held, err := o.roles.get(wanted.Namespace, wanted.Name)
	if err != nil {
		return nil, fmt.Errorf("reading the Role %s: %w", wanted.Name, err)
	}
	// During a refusal nobody knows the names, so the ones from before stay.
	if held != nil && !o.watched.sequencerAccess.isRefused(o.watched.sequencers) && !reflect.DeepEqual(held.Rules, wanted.Rules) {
		next := &role{Role: *held.DeepCopy()}
		next.APIVersion, next.Kind, next.Rules = wanted.APIVersion, wanted.Kind, wanted.Rules
		err := o.replaceShared(rolesPath(next.Namespace)+"/"+next.Name, "Role "+next.Name, next)
		if refused := new(refusedWrite); errors.As(err, &refused) {
			return nil, &refused.refusedCreate
		}
		if err != nil {
			return nil, err
		}
	}
	return ensureOwned(o.roleBindings, r, newClockBinding(r))
}
