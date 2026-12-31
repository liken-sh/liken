package main

// The access of the tuners and the chord finders to the sound of audio-api.
//
// audio-api asks the API server whether the account of a tuner may get
// sources/audio, which is a question about the whole cluster. The operator
// writes the names of the Sources into the one ClusterRole of the tuners,
// and the accounts into its binding. So a tuner can also hear the Sources
// of another Recorder that has one, and no others. A chord finder shares the role, and can
// hear the same ones. No screen can hear any.

import (
	"errors"
	"fmt"
	"slices"

	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/equality"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// tunerRole is the ClusterRole in deploy/rbac.yaml, and also the
// ClusterRoleBinding of it.
const tunerRole = "recorder-tuner"

// tunerAccess is what a pass learned about the role and the binding.
type tunerAccess struct {
	// missing says why nobody has access, and is nil when they do.
	missing *waiting

	// unknown is true while the answer is still on its way, and another pass
	// follows it.
	unknown bool
}

// soundRules returns the rules that let their holder hear these Sources.
//
// A rule without resourceNames would be about every Source of the cluster,
// so there is no rule without a name.
func soundRules(sources []string) []rbacv1.PolicyRule {
	if len(sources) == 0 {
		return nil
	}
	return []rbacv1.PolicyRule{{APIGroups: []string{audioDriver}, Resources: []string{"sources/audio"}, ResourceNames: sources, Verbs: []string{"get"}}}
}

// tunedSources returns the names of the Sources that a Recorder's Studio has
// now, sorted.
func (c *cluster) tunedSources(r *recording.Recorder) []string {
	var names []string
	for _, each := range c.studios[r.Metadata.Namespace+"/"+r.Spec.Studio].Status.Sources {
		if each.Source != "" {
			names = append(names, each.Source)
		}
	}
	return sortedNames(names)
}

func sortedNames(names []string) []string {
	slices.Sort(names)
	return slices.Compact(names)
}

// settleTunerAccess gives the tuners and the chord finders the access to their Sources,
// and takes away every other one. After an update from a release in which the
// screens had it, that includes the screens.
func (o *operator) settleTunerAccess(recorders []recording.Recorder, c *cluster) (tunerAccess, error) {
	// Ask before the stores are read. The answer can arrive between the two,
	// and an object that is there would then look like a missing one.
	answered := o.watched.answeredTuner()
	role, binding := heldAlone[clusterRole](o.watched.tunerRole), heldAlone[clusterRoleBinding](o.watched.tunerBinding)
	var sources []string
	var subjects []rbacv1.Subject
	for _, kind := range soundPods {
		for _, each := range o.withAccount(recorders, kind.name, kind.wanted) {
			sources, subjects = append(sources, kind.sources(c, each)...), append(subjects, accountOf(each, kind.name))
		}
	}
	err := errors.Join(o.setRules(role, soundRules(sortedNames(sources))), o.bind(binding, subjects))
	var refused *refusedWrite
	switch {
	case errors.As(err, &refused):
		return tunerAccess{missing: &waiting{reasonAccessMissing, sentence(refused.Error()) + ". Apply the operator's manifests of this release"}}, err
	case apiclient.Stale(err):
		return tunerAccess{unknown: true}, nil
	case err != nil:
		return tunerAccess{unknown: true}, err
	case role != nil && binding != nil:
		return tunerAccess{}, nil
	case !answered:
		return tunerAccess{unknown: true}, nil
	}
	return tunerAccess{missing: &waiting{reasonAccessMissing, fmt.Sprintf("The operator finds no ClusterRole and ClusterRoleBinding named %s, so the tuner and the chord finder can't hear anything. Apply the operator's manifests of this release", tunerRole)}}, nil
}

// setRules does nothing without a role.
func (o *operator) setRules(held *clusterRole, rules []rbacv1.PolicyRule) error {
	if held == nil || equality.Semantic.DeepEqual(held.Rules, rules) {
		return nil
	}
	held.APIVersion, held.Kind, held.Rules = rbacv1.SchemeGroupVersion.String(), "ClusterRole", rules
	return o.replaceShared(rbacPath+"clusterroles/"+held.Name, "ClusterRole "+held.Name, held)
}
