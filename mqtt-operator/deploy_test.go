package main

import (
	"bytes"
	"os"
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"sigs.k8s.io/yaml"
)

// documents decodes each YAML document of a file of deploy/ into a new
// value that decode returns.
func documents(t *testing.T, file string) [][]byte {
	t.Helper()
	raw, err := os.ReadFile("deploy/" + file)
	if err != nil {
		t.Fatalf("reading deploy/%s: %v", file, err)
	}
	var out [][]byte
	for document := range bytes.SplitSeq(raw, []byte("\n---\n")) {
		if strings.Contains(string(document), "kind:") {
			out = append(out, document)
		}
	}
	return out
}

// The operator finds its image in its own pod by container name, and
// reads its settings from environment variables. The Deployment must
// define all of them, with values that readSettings accepts.
func TestTheDeploymentSetsWhatTheOperatorReads(t *testing.T) {
	var deployment appsv1.Deployment
	if err := yaml.Unmarshal(documents(t, "operator.yaml")[0], &deployment); err != nil {
		t.Fatalf("decoding deploy/operator.yaml: %v", err)
	}
	containers := deployment.Spec.Template.Spec.Containers
	if len(containers) != 1 || containers[0].Name != operatorContainer {
		t.Fatalf("containers = %+v, want one named %s", containers, operatorContainer)
	}
	values := map[string]string{}
	var names []string
	for _, variable := range containers[0].Env {
		names = append(names, variable.Name)
		values[variable.Name] = variable.Value
	}
	for _, want := range []string{podNameVariable, podNamespaceVariable, mosquittoImageVariable} {
		if !slices.Contains(names, want) {
			t.Errorf("the operator's environment %v has no %s", names, want)
		}
	}
	s, err := readSettings(func(name string) string { return values[name] })
	if err != nil {
		t.Errorf("the Deployment's settings: %v", err)
	}
	if s.caKeyType != defaultSettings().caKeyType || s.leafLifetime != defaultSettings().leafLifetime {
		t.Errorf("the Deployment sets %+v, want the defaults of the code", s)
	}
}

// The signer asks whether a ServiceAccount may use the signer, and the
// ClusterRole of the base is what a RoleBinding grants for it.
func TestTheClientRoleGrantsUseOfTheSigner(t *testing.T) {
	var role rbacv1.ClusterRole
	if err := yaml.Unmarshal(documents(t, "client-role.yaml")[0], &role); err != nil {
		t.Fatalf("decoding deploy/client-role.yaml: %v", err)
	}
	if role.Name != clientRoleName || len(role.Rules) != 1 {
		t.Fatalf("the ClusterRole is %s with %d rules, want %s with one", role.Name, len(role.Rules), clientRoleName)
	}
	rule := role.Rules[0]
	if !slices.Equal(rule.Verbs, []string{signerRuleUseVerb}) || !slices.Equal(rule.ResourceNames, []string{signerName}) ||
		!slices.Equal(rule.Resources, []string{signerRuleResource}) || !slices.Equal(rule.APIGroups, []string{signerRuleGroup}) {
		t.Errorf("the rule is %+v, want use on signers %s in %s", rule, signerName, signerRuleGroup)
	}
}

// The admission policy and the operator name the same signer.
func TestTheAdmissionPolicyMatchesTheSigner(t *testing.T) {
	policy := string(documents(t, "admission-policy.yaml")[0])
	if !strings.Contains(policy, "object.spec.signerName == '"+signerName+"'") {
		t.Errorf("the admission policy does not match the signer %s", signerName)
	}
}
