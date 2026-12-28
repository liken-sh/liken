package main

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	admission "k8s.io/api/admissionregistration/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	attributes "k8s.io/apiserver/pkg/admission"
	"k8s.io/apiserver/pkg/admission/plugin/cel"
	"k8s.io/apiserver/pkg/admission/plugin/webhook/matchconditions"
	celconfig "k8s.io/apiserver/pkg/apis/cel"
	"k8s.io/apiserver/pkg/authentication/user"
	"k8s.io/apiserver/pkg/authorization/authorizer"
	"k8s.io/apiserver/pkg/cel/environment"
	"sigs.k8s.io/yaml"

	"github.com/liken-sh/liken/studio-operator/studio"
)

const policyFile = "deploy/admission-policy.yaml"

// policy evaluates a ValidatingAdmissionPolicy with the code of the API
// server.
type policy struct {
	conditions, validations cel.ConditionEvaluator
}

func commandsPolicy(t *testing.T) policy {
	t.Helper()
	spec := readManifest[admission.ValidatingAdmissionPolicy](t, policyFile, "kind: ValidatingAdmissionPolicy\n").Spec
	compiler, err := cel.NewCompositedCompiler(environment.MustBaseEnvSet(environment.DefaultCompatibilityVersion()))
	if err != nil {
		t.Fatal(err)
	}
	// One type serves for both kinds, because each expression gives a bool.
	compile := func(count int, expression func(int) string) cel.ConditionEvaluator {
		var all []cel.ExpressionAccessor
		for i := range count {
			all = append(all, &matchconditions.MatchCondition{Name: "one", Expression: expression(i)})
		}
		evaluator := compiler.CompileCondition(all, cel.OptionalVariableDeclarations{HasAuthorizer: true}, environment.NewExpressions)
		if faults := evaluator.CompilationErrors(); len(faults) != 0 {
			t.Fatalf("the policy doesn't compile: %v", faults)
		}
		return evaluator
	}
	return policy{
		conditions:  compile(len(spec.MatchConditions), func(i int) string { return spec.MatchConditions[i].Expression }),
		validations: compile(len(spec.Validations), func(i int) string { return spec.Validations[i].Expression }),
	}
}

// allows reports whether the policy accepts a write of a Mixer's status by a
// client that has these verbs on mixers/status.
func (p policy) allows(t *testing.T, before, after map[string]any, verbs ...string) bool {
	t.Helper()
	may := authorizer.AuthorizerFunc(func(_ context.Context, a authorizer.Attributes) (authorizer.Decision, string, error) {
		if a.GetAPIGroup() == studio.APIGroup && a.GetResource() == "mixers" && a.GetSubresource() == "status" && a.GetName() == "rack" && slices.Contains(verbs, a.GetVerb()) {
			return authorizer.DecisionAllow, "", nil
		}
		return authorizer.DecisionNoOpinion, "", nil
	})
	object, old := &unstructured.Unstructured{Object: after}, &unstructured.Unstructured{Object: before}
	kind := schema.GroupVersionKind{Group: studio.APIGroup, Version: "v1alpha1", Kind: studio.MixerKind}
	a := &attributes.VersionedAttributes{
		Attributes: attributes.NewAttributesRecord(object, old, kind, "", "rack", mixersResource, "status", attributes.Update, nil, false, &user.DefaultInfo{Name: "someone"}),
		// The API server gives the policy both copies in this form.
		VersionedObject: attributes.NewLazyObject(object), VersionedOldObject: attributes.NewLazyObject(old),
	}
	allTrue := func(evaluator cel.ConditionEvaluator) bool {
		results, _, err := evaluator.ForInput(t.Context(), a, cel.CreateAdmissionRequest(a, metav1.GroupVersionResource(mixersResource), metav1.GroupVersionKind(kind)),
			cel.OptionalVariableBindings{Authorizer: may}, nil, celconfig.RuntimeCELCostBudget)
		if err != nil {
			t.Fatal(err)
		}
		return !slices.ContainsFunc(results, func(r cel.EvaluationResult) bool {
			if r.Error != nil {
				t.Fatalf("evaluating the policy: %v", r.Error)
			}
			return r.EvalResult.Value() != true
		})
	}
	return !allTrue(p.conditions) || allTrue(p.validations)
}

func TestAClientChangesOnlyTheCommandsOfAMixer(t *testing.T) {
	p := commandsPolicy(t)
	written := rackMixer()
	written.Metadata.Name = "rack"
	written.Status = studio.MixerStatus{
		Address: mixerAddress, Model: "XR18", Source: studio.SelectedSource{Source: "rack-usb", Node: "node-1"},
		Inputs: []studio.MixerInput{{Number: 9, Name: "Vocal"}},
	}
	fresh := clone(written)
	delete(fresh, "status")
	command := map[string]any{"9": clone(studio.MuteCommand{ID: "a", At: time.Now(), Muted: true})}
	cases := []struct {
		name   string
		before map[string]any
		change func(object map[string]any)
		want   bool
	}{
		{"a mute", clone(written), func(o map[string]any) { merge(o, "status", "commands")["mute"] = command }, true},
		{"a mute before the operator wrote a status", fresh, func(o map[string]any) { merge(o, "status", "commands")["mute"] = command }, true},
		{"nothing", clone(written), func(map[string]any) {}, true},
		{"another source", clone(written), func(o map[string]any) { merge(o, "status", "source")["source"] = "other" }, false},
		{"another source with a mute", clone(written), func(o map[string]any) {
			merge(o, "status", "commands")["mute"] = command
			merge(o, "status", "source")["source"] = "other"
		}, false},
		{"a result", clone(written), func(o map[string]any) { merge(o, "status", "results", "mute")["9"] = clone(confirmed("a")) }, false},
		{"another name of an input", clone(written), func(o map[string]any) {
			merge(o, "status")["inputs"].([]any)[0].(map[string]any)["name"] = "Kick"
		}, false},
		{"a source before the operator wrote a status", fresh, func(o map[string]any) { merge(o, "status", "source")["source"] = "other" }, false},
		{"no model", clone(written), func(o map[string]any) { delete(merge(o, "status"), "model") }, false},
		{"no status", clone(written), func(o map[string]any) { delete(o, "status") }, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			after := clone(c.before)
			c.change(after)
			if got := p.allows(t, c.before, after, "get", "patch"); got != c.want {
				t.Errorf("a client that can patch the status is allowed: %t, want %t", got, c.want)
			}
			if !p.allows(t, c.before, after, "get", "update") {
				t.Error("the operator, which can update the status, is refused")
			}
		})
	}
}

// Without its binding a policy does nothing, and without its place in the
// base nobody installs it.
func TestThePolicyIsBoundAndInstalled(t *testing.T) {
	held := readManifest[admission.ValidatingAdmissionPolicy](t, policyFile, "kind: ValidatingAdmissionPolicy\n")
	if *held.Spec.FailurePolicy != admission.Fail {
		t.Errorf("the failure policy is %s, want Fail", *held.Spec.FailurePolicy)
	}
	rule := held.Spec.MatchConstraints.ResourceRules[0]
	if !slices.Equal(rule.Operations, []admission.OperationType{admission.Update}) || !slices.Equal(rule.Resources, []string{"mixers/status"}) || !slices.Equal(rule.APIGroups, []string{studio.APIGroup}) {
		t.Errorf("the policy matches %+v, want an update of mixers/status", rule)
	}
	binding := readManifest[admission.ValidatingAdmissionPolicyBinding](t, policyFile, "kind: ValidatingAdmissionPolicyBinding")
	if binding.Spec.PolicyName != held.Name || !slices.Equal(binding.Spec.ValidationActions, []admission.ValidationAction{admission.Deny}) {
		t.Errorf("the binding is %+v, want one that denies for %s", binding.Spec, held.Name)
	}
	raw, err := os.ReadFile("deploy/kustomization.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var base struct {
		Resources []string `json:"resources"`
	}
	if err := yaml.Unmarshal(raw, &base); err != nil || !slices.Contains(base.Resources, "admission-policy.yaml") {
		t.Errorf("the base has the resources %v, %v, want the policy among them", base.Resources, err)
	}
}
