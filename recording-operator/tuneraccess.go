package main

// The access of the tuners to the sound of audio-api.
//
// audio-api asks the API server whether the account of a screen may get
// sources/audio, which is a question about the whole cluster. The operator
// writes the names of the Sources into the one ClusterRole of the tuners,
// and the accounts into its binding. So a screen can also hear the Sources
// of another Recorder that has a tuner, and no others.

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/equality"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/recording-operator/recording"
)

// tunerRole is the ClusterRole in deploy/rbac.yaml, and also the
// ClusterRoleBinding of it.
const tunerRole = "recorder-tuner"

// tunerAccess is what a pass learned about the role and the binding.
type tunerAccess struct {
	// missing says why no tuner has access, and is nil when they do.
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

// settleTunerAccess gives the screens that have a tuner the access to the
// Sources of their Studios, and takes away every other one.
func (o *operator) settleTunerAccess(recorders []recording.Recorder, c *cluster) (tunerAccess, error) {
	// Ask before the stores are read. The answer can arrive between the two,
	// and an object that is there would then look like a missing one.
	answered := o.watched.answeredTuner()
	role, binding := heldAlone[clusterRole](o.watched.tunerRole), heldAlone[clusterRoleBinding](o.watched.tunerBinding)
	screens := o.screensThat(recorders, func(s recording.RecorderSpec) bool { return s.Tunes() != nil })
	var sources []string
	for _, each := range screens {
		sources = append(sources, c.tunedSources(each)...)
	}
	err := errors.Join(o.setRules(role, soundRules(sortedNames(sources))), o.bindScreens(binding, screens))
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
	return tunerAccess{missing: &waiting{reasonAccessMissing, fmt.Sprintf("The operator finds no ClusterRole and ClusterRoleBinding named %s, so the tuner can't hear anything. Apply the operator's manifests of this release", tunerRole)}}, nil
}

// setRules does nothing without a role.
func (o *operator) setRules(held *clusterRole, rules []rbacv1.PolicyRule) error {
	if held == nil || equality.Semantic.DeepEqual(held.Rules, rules) {
		return nil
	}
	held.APIVersion, held.Kind, held.Rules = rbacv1.SchemeGroupVersion.String(), "ClusterRole", rules
	return o.replaceShared(rbacPath+"clusterroles/"+held.Name, "ClusterRole "+held.Name, held)
}

// reportTuner writes TunerReady, a condition that only a Recorder with a
// tuner has. It says nothing about audio-api, whose answer only the screen
// sees.
func (o *operator) reportTuner(r *recording.Recorder, c *cluster, access tunerAccess) error {
	if r.Metadata.DeletionTimestamp != nil {
		return nil
	}
	if r.Spec.Tunes() == nil {
		return o.updateRecorder(r, func(s *recording.RecorderStatus) { dropCondition(s, conditionTunerReady) })
	}
	if access.unknown {
		return nil
	}
	sources, why := c.tunedSources(r), access.missing
	_, found := c.studios[r.Metadata.Namespace+"/"+r.Spec.Studio]
	switch {
	case why != nil:
	case !o.hasAccount(r):
		why = &waiting{reasonScreenStarting, fmt.Sprintf("The screen has no ServiceAccount %s of its own yet, so it can't have access to the sound. The %s condition says why", screenName(r), conditionScreenReady)}
	case !found:
		why = &waiting{reasonNoSource, fmt.Sprintf("The namespace %s has no Studio named %s, so the tuner has nothing to listen to", r.Metadata.Namespace, r.Spec.Studio)}
	case len(sources) == 0:
		why = &waiting{reasonNoSource, fmt.Sprintf("The Studio %s has no Source now, so the tuner has nothing to listen to. Check that the audio interface is on. The Ready condition of the Studio says what is missing", r.Spec.Studio)}
	}
	next := conditions.Condition{Type: conditionTunerReady, Status: conditions.True, Reason: reasonTunerReady,
		Message: "The tuner has access to the sound of " + strings.Join(sources, ", ")}
	if why != nil {
		next.Status, next.Reason, next.Message = conditions.False, why.reason, why.message
	}
	return o.updateRecorder(r, nil, next)
}
