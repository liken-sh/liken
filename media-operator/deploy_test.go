package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/google/cel-go/cel"
	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	"sigs.k8s.io/yaml"
)

// bundleDeletePolicy decodes the policy that limits which
// ClusterTrustBundles media-api may delete.
func bundleDeletePolicy(t *testing.T) admissionregistrationv1.ValidatingAdmissionPolicy {
	t.Helper()
	raw, err := os.ReadFile("deploy/admission-policy.yaml")
	mustSucceed(t, err)
	for document := range bytes.SplitSeq(raw, []byte("\n---\n")) {
		var policy admissionregistrationv1.ValidatingAdmissionPolicy
		mustSucceed(t, yaml.Unmarshal(document, &policy))
		if policy.Kind == "ValidatingAdmissionPolicy" && policy.Name == "media-api-trust-bundles" {
			return policy
		}
	}
	t.Fatalf("deploy/admission-policy.yaml has no ValidatingAdmissionPolicy media-api-trust-bundles")
	return admissionregistrationv1.ValidatingAdmissionPolicy{}
}

// evaluatePolicy runs one CEL expression with the variables that the
// API server gives a ValidatingAdmissionPolicy for a DELETE.
func evaluatePolicy(t *testing.T, expression string, oldObject, request map[string]any) bool {
	t.Helper()
	env, err := cel.NewEnv(cel.Variable("oldObject", cel.DynType), cel.Variable("request", cel.DynType))
	mustSucceed(t, err)
	ast, issues := env.Compile(expression)
	mustSucceed(t, issues.Err())
	program, err := env.Program(ast)
	mustSucceed(t, err)
	out, _, err := program.Eval(map[string]any{"oldObject": oldObject, "request": request})
	mustSucceed(t, err)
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
	oldObject := map[string]any{"metadata": metadata, "spec": spec}
	request := map[string]any{"userInfo": map[string]any{"username": user}}
	for _, condition := range policy.Spec.MatchConditions {
		if !evaluatePolicy(t, condition.Expression, oldObject, request) {
			return true
		}
	}
	for _, rule := range policy.Spec.Validations {
		if !evaluatePolicy(t, rule.Expression, oldObject, request) {
			return false
		}
	}
	return true
}

// media-api's ClusterRole lets it delete any ClusterTrustBundle,
// because RBAC cannot name a cluster-scoped object by its labels. The
// policy lets it delete only the bundles of its own signer.
func TestMediaAPIDeletesOnlyItsOwnBundles(t *testing.T) {
	const mediaAPI = "system:serviceaccount:liken-system:media-api"
	ours := map[string]any{mediaBundleLabel: "true"}
	cases := []struct {
		name   string
		user   string
		signer string
		labels map[string]any
		want   bool
	}{
		{"a bundle of the signer", mediaAPI, mediaSignerName, ours, true},
		{"a bundle of another signer", mediaAPI, "display.liken.sh/api", ours, false},
		{"a bundle with no signer", mediaAPI, "", ours, false},
		{"a bundle of the signer without the label", mediaAPI, mediaSignerName, nil, false},
		{"a bundle of the signer with the label false", mediaAPI, mediaSignerName,
			map[string]any{mediaBundleLabel: "false"}, false},
		{"media-api of another namespace", "system:serviceaccount:studio:media-api", "display.liken.sh/api", ours, false},
		{"another user", "system:serviceaccount:liken-system:display-api", "display.liken.sh/api", nil, true},
	}
	policy := bundleDeletePolicy(t)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mustMatch(t, deletes(t, policy, c.user, c.signer, c.labels), c.want)
		})
	}
}

func TestTheBundlePolicyMatchesEachDeleteAndIsBound(t *testing.T) {
	policy := bundleDeletePolicy(t)
	rules := policy.Spec.MatchConstraints.ResourceRules
	mustMatch(t, len(rules), 1)
	mustMatchAll(t, rules[0].Resources, []string{"clustertrustbundles"})
	mustMatch(t, len(rules[0].Operations), 1)
	mustMatch(t, rules[0].Operations[0], admissionregistrationv1.Delete)
	mustMatch(t, *policy.Spec.FailurePolicy, admissionregistrationv1.Fail)
	raw, err := os.ReadFile("deploy/admission-policy.yaml")
	mustSucceed(t, err)
	mustMatch(t, strings.Contains(string(raw), "policyName: media-api-trust-bundles"), true)
}

func TestMediaNeedsNoEquipmentPermissions(t *testing.T) {
	raw, err := os.ReadFile("deploy/rbac.yaml")
	mustSucceed(t, err)
	mustMatch(t, strings.Contains(string(raw), "equipment.liken.sh"), false)
}
