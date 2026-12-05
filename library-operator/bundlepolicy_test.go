package main

import (
	"bytes"
	"os"
	"testing"

	"github.com/google/cel-go/cel"
	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	"sigs.k8s.io/yaml"
)

// bundleDeleteDocuments decodes the policy that limits which
// ClusterTrustBundles library-operator may delete, and its binding.
func bundleDeleteDocuments(t *testing.T) (admissionregistrationv1.ValidatingAdmissionPolicy, admissionregistrationv1.ValidatingAdmissionPolicyBinding) {
	t.Helper()
	raw, err := os.ReadFile("deploy/gossip-admission-policy.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var policy admissionregistrationv1.ValidatingAdmissionPolicy
	var binding admissionregistrationv1.ValidatingAdmissionPolicyBinding
	for document := range bytes.SplitSeq(raw, []byte("\n---\n")) {
		var probe admissionregistrationv1.ValidatingAdmissionPolicy
		if err := yaml.Unmarshal(document, &probe); err != nil || probe.Name != "library-operator-trust-bundles" {
			continue
		}
		switch probe.Kind {
		case "ValidatingAdmissionPolicy":
			policy = probe
		case "ValidatingAdmissionPolicyBinding":
			if err := yaml.Unmarshal(document, &binding); err != nil {
				t.Fatal(err)
			}
		}
	}
	if policy.Name == "" || binding.Name == "" {
		t.Fatal("deploy/gossip-admission-policy.yaml has no policy and binding library-operator-trust-bundles")
	}
	return policy, binding
}

// evaluatePolicy runs one CEL expression with the variables that the
// API server gives a ValidatingAdmissionPolicy for a DELETE.
func evaluatePolicy(t *testing.T, expression string, variables map[string]any) bool {
	t.Helper()
	env, err := cel.NewEnv(cel.Variable("oldObject", cel.DynType), cel.Variable("request", cel.DynType))
	if err != nil {
		t.Fatal(err)
	}
	ast, issues := env.Compile(expression)
	if issues.Err() != nil {
		t.Fatalf("compiling %q: %v", expression, issues.Err())
	}
	program, err := env.Program(ast)
	if err != nil {
		t.Fatal(err)
	}
	out, _, err := program.Eval(variables)
	if err != nil {
		t.Fatalf("evaluating %q: %v", expression, err)
	}
	return out.Value() == true
}

// deletes reports whether the policy lets the user delete a bundle of
// the signer with the labels.
func deletes(t *testing.T, policy admissionregistrationv1.ValidatingAdmissionPolicy, user, signer string,
	labels map[string]any) bool {
	t.Helper()
	metadata := map[string]any{"name": "a-bundle"}
	if labels != nil {
		metadata["labels"] = labels
	}
	spec := map[string]any{"trustBundle": "a PEM bundle"}
	if signer != "" {
		spec["signerName"] = signer
	}
	variables := map[string]any{
		"oldObject": map[string]any{"metadata": metadata, "spec": spec},
		"request":   map[string]any{"userInfo": map[string]any{"username": user}},
	}
	for _, condition := range policy.Spec.MatchConditions {
		if !evaluatePolicy(t, condition.Expression, variables) {
			return true
		}
	}
	for _, rule := range policy.Spec.Validations {
		if !evaluatePolicy(t, rule.Expression, variables) {
			return false
		}
	}
	return true
}

// library-operator's ClusterRole lets it delete any ClusterTrustBundle,
// because RBAC cannot name a cluster-scoped object by its labels. The
// policy lets it delete only the bundles of its own signer.
func TestLibraryOperatorDeletesOnlyItsOwnBundles(t *testing.T) {
	const operator = "system:serviceaccount:liken-system:library-operator"
	ours := map[string]any{gossipBundleLabelKey: gossipBundleLabelValue}
	cases := []struct {
		name, user, signer string
		labels             map[string]any
		want               bool
	}{
		{"a bundle of the signer", operator, gossipSignerName, ours, true},
		{"a bundle of another signer", operator, "display.liken.sh/api", ours, false},
		{"a bundle with no signer", operator, "", ours, false},
		{"a bundle of the signer without the label", operator, gossipSignerName, nil, false},
		{"a bundle of the signer with another label value", operator, gossipSignerName,
			map[string]any{gossipBundleLabelKey: "something-else"}, false},
		{"library-operator of another namespace, for another signer's bundle",
			"system:serviceaccount:studio:library-operator", "display.liken.sh/api", ours, false},
		{"another user", "system:serviceaccount:liken-system:display-api", "display.liken.sh/api", nil, true},
	}
	policy, _ := bundleDeleteDocuments(t)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := deletes(t, policy, c.user, c.signer, c.labels); got != c.want {
				t.Errorf("the policy lets %s delete the bundle: %v, want %v", c.user, got, c.want)
			}
		})
	}
}

// The policy checks each delete, refuses when it cannot evaluate, and
// its binding denies what it refuses.
func TestTheBundlePolicyMatchesEachDeleteAndIsBound(t *testing.T) {
	policy, binding := bundleDeleteDocuments(t)
	rules := policy.Spec.MatchConstraints.ResourceRules
	if len(rules) != 1 {
		t.Fatalf("the policy has the rules %+v, want one", rules)
	}
	if got := rules[0].Resources; len(got) != 1 || got[0] != "clustertrustbundles" {
		t.Errorf("the resources are %v, want clustertrustbundles", got)
	}
	if got := rules[0].Operations; len(got) != 1 || got[0] != admissionregistrationv1.Delete {
		t.Errorf("the operations are %v, want DELETE", got)
	}
	if *policy.Spec.FailurePolicy != admissionregistrationv1.Fail {
		t.Errorf("failurePolicy is %v, want Fail", *policy.Spec.FailurePolicy)
	}
	if binding.Spec.PolicyName != policy.Name {
		t.Errorf("the binding names the policy %q, want %q", binding.Spec.PolicyName, policy.Name)
	}
	if got := binding.Spec.ValidationActions; len(got) != 1 || got[0] != admissionregistrationv1.Deny {
		t.Errorf("the binding's actions are %v, want Deny", got)
	}
}
