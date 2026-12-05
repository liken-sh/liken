package main

import (
	"testing"

	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	"sigs.k8s.io/yaml"
)

// bundleDeletePolicy decodes the policy that limits which
// ClusterTrustBundles mqtt-operator may delete, and its binding.
func bundleDeletePolicy(t *testing.T) (admissionregistrationv1.ValidatingAdmissionPolicy, admissionregistrationv1.ValidatingAdmissionPolicyBinding) {
	t.Helper()
	var policy admissionregistrationv1.ValidatingAdmissionPolicy
	var binding admissionregistrationv1.ValidatingAdmissionPolicyBinding
	for _, document := range documents(t, "admission-policy.yaml") {
		var probe admissionregistrationv1.ValidatingAdmissionPolicy
		if err := yaml.Unmarshal(document, &probe); err != nil || probe.Name != "mqtt-operator-trust-bundles" {
			continue
		}
		switch probe.Kind {
		case "ValidatingAdmissionPolicy":
			policy = probe
		case "ValidatingAdmissionPolicyBinding":
			if err := yaml.Unmarshal(document, &binding); err != nil {
				t.Fatalf("decoding the binding: %v", err)
			}
		}
	}
	if policy.Name == "" || binding.Name == "" {
		t.Fatal("deploy/admission-policy.yaml has no policy and binding mqtt-operator-trust-bundles")
	}
	return policy, binding
}

// deletes reports whether the policy lets the user delete a bundle with
// the signer, the labels, and the name.
func deletes(t *testing.T, policy admissionregistrationv1.ValidatingAdmissionPolicy, user, signer, name string,
	labels map[string]any) bool {
	t.Helper()
	metadata := map[string]any{"name": name}
	if labels != nil {
		metadata["labels"] = labels
	}
	spec := map[string]any{"trustBundle": "a PEM bundle"}
	if signer != "" {
		spec["signerName"] = signer
	}
	oldObject := map[string]any{"metadata": metadata, "spec": spec}
	request := map[string]any{"userInfo": map[string]any{"username": user}}
	env := map[string]any{"oldObject": oldObject, "request": request}
	for _, condition := range policy.Spec.MatchConditions {
		if !evaluateWith(t, condition.Expression, env) {
			return true
		}
	}
	for _, rule := range policy.Spec.Validations {
		if !evaluateWith(t, rule.Expression, env) {
			return false
		}
	}
	return true
}

// mqtt-operator's ClusterRole lets it delete any ClusterTrustBundle,
// because RBAC cannot name a cluster-scoped object by its labels. The
// policy lets it delete only the bundles that it creates.
func TestMQTTOperatorDeletesOnlyItsOwnBundles(t *testing.T) {
	const operator = "system:serviceaccount:liken-system:mqtt-operator"
	signed := map[string]any{bundleLabel: "true"}
	external := map[string]any{managedByLabel: managedByValue, brokerLabel: "home"}
	cases := []struct {
		name, user, signer, bundle string
		labels                     map[string]any
		want                       bool
	}{
		{"a bundle of the signer", operator, signerName, "mqtt.liken.sh:client:1", signed, true},
		{"a bundle of another signer", operator, "display.liken.sh/api", "display.liken.sh:api:1", signed, false},
		{"a bundle of the signer without the label", operator, signerName, "mqtt.liken.sh:client:1", nil, false},
		{"a bundle of the signer with the label false", operator, signerName, "mqtt.liken.sh:client:1",
			map[string]any{bundleLabel: "false"}, false},
		{"the bundle of an external Broker", operator, "", "mqtt.liken.sh.media.home", external, true},
		{"a bundle with no signer and another name", operator, "", "corp-root", external, false},
		{"a bundle with no signer and no label", operator, "", "mqtt.liken.sh.media.home", nil, false},
		{"a bundle with no signer and another manager", operator, "", "mqtt.liken.sh.media.home",
			map[string]any{managedByLabel: "helm"}, false},
		{"a bundle of another signer with the external labels", operator, "display.liken.sh/api", "mqtt.liken.sh.media.home", external, false},
		{"mqtt-operator of another namespace, for another signer's bundle", "system:serviceaccount:studio:mqtt-operator", "display.liken.sh/api", "x", signed, false},
		{"another user", "system:serviceaccount:liken-system:display-api", "display.liken.sh/api", "x", nil, true},
	}
	policy, _ := bundleDeletePolicy(t)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := deletes(t, policy, c.user, c.signer, c.bundle, c.labels); got != c.want {
				t.Errorf("the policy lets %s delete the bundle: %v, want %v", c.user, got, c.want)
			}
		})
	}
}

// The policy checks each delete, refuses when it cannot evaluate, and
// its binding denies what it refuses.
func TestTheBundlePolicyMatchesEachDeleteAndIsBound(t *testing.T) {
	policy, binding := bundleDeletePolicy(t)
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
