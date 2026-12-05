package main

import (
	"bytes"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/cel-go/cel"
	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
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

// The operator reads its settings from environment variables. The
// Deployment must define all of them, with values that readSettings
// accepts.
func TestTheDeploymentSetsWhatTheOperatorReads(t *testing.T) {
	var deployment appsv1.Deployment
	if err := yaml.Unmarshal(documents(t, "operator.yaml")[0], &deployment); err != nil {
		t.Fatalf("decoding deploy/operator.yaml: %v", err)
	}
	containers := deployment.Spec.Template.Spec.Containers
	if len(containers) != 1 {
		t.Fatalf("containers = %+v, want one", containers)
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
	if s.certificates != defaultCertificateSettings() {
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
	if !slices.Equal(rule.Verbs, []string{"use"}) || !slices.Equal(rule.ResourceNames, []string{signerName}) ||
		!slices.Equal(rule.Resources, []string{"signers"}) || !slices.Equal(rule.APIGroups, []string{"certificates.k8s.io"}) {
		t.Errorf("the rule is %+v, want use on signers %s in certificates.k8s.io", rule, signerName)
	}
}

// admissionPolicy decodes the policy and its binding.
func admissionPolicy(t *testing.T) (admissionregistrationv1.ValidatingAdmissionPolicy, admissionregistrationv1.ValidatingAdmissionPolicyBinding) {
	t.Helper()
	var policy admissionregistrationv1.ValidatingAdmissionPolicy
	var binding admissionregistrationv1.ValidatingAdmissionPolicyBinding
	files := documents(t, "admission-policy.yaml")
	if err := yaml.Unmarshal(files[0], &policy); err != nil {
		t.Fatalf("decoding the policy: %v", err)
	}
	if err := yaml.Unmarshal(files[1], &binding); err != nil {
		t.Fatalf("decoding the binding: %v", err)
	}
	return policy, binding
}

// evaluate runs one CEL expression of the policy against a request, with
// the variables that the API server gives a ValidatingAdmissionPolicy.
func evaluate(t *testing.T, expression string, object, request map[string]any) bool {
	t.Helper()
	return evaluateWith(t, expression, map[string]any{"object": object, "request": request})
}

// evaluateWith runs one CEL expression with the variables of a
// ValidatingAdmissionPolicy: object or oldObject, and request.
func evaluateWith(t *testing.T, expression string, variables map[string]any) bool {
	t.Helper()
	var options []cel.EnvOption
	for name := range variables {
		options = append(options, cel.Variable(name, cel.DynType))
	}
	env, err := cel.NewEnv(options...)
	if err != nil {
		t.Fatalf("building the CEL environment: %v", err)
	}
	ast, issues := env.Compile(expression)
	if issues.Err() != nil {
		t.Fatalf("compiling %q: %v", expression, issues.Err())
	}
	program, err := env.Program(ast)
	if err != nil {
		t.Fatalf("planning %q: %v", expression, err)
	}
	out, _, err := program.Eval(variables)
	if err != nil {
		t.Fatalf("evaluating %q: %v", expression, err)
	}
	return out.Value() == true
}

// admits reports whether the policy lets the user create a request for
// the signer that names the node.
func admits(t *testing.T, policy admissionregistrationv1.ValidatingAdmissionPolicy, user, signer, node string) bool {
	t.Helper()
	object := map[string]any{"spec": map[string]any{"signerName": signer, "nodeName": node}}
	request := map[string]any{"userInfo": map[string]any{"username": user}}
	for _, condition := range policy.Spec.MatchConditions {
		if !evaluate(t, condition.Expression, object, request) {
			return true
		}
	}
	for _, rule := range policy.Spec.Validations {
		if !evaluate(t, rule.Expression, object, request) {
			return false
		}
	}
	return true
}

func TestTheAdmissionPolicyAllowsOnlyTheKubeletOfTheNamedNode(t *testing.T) {
	policy, _ := admissionPolicy(t)
	cases := []struct {
		name, user, signer string
		admitted           bool
	}{
		{"the kubelet of the node", "system:node:node-1", signerName, true},
		{"the kubelet of another node", "system:node:node-2", signerName, false},
		{"a ServiceAccount", "system:serviceaccount:media:player", signerName, false},
		{"a person", "admin", signerName, false},
		{"a person, for another signer", "admin", "example.com/server", true},
		{"a person, for another signer of the group", "admin", "mqtt.liken.sh/server", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := admits(t, policy, c.user, c.signer, "node-1"); got != c.admitted {
				t.Errorf("the policy admits a request from %s for %s on node-1: %v, want %v", c.user, c.signer, got, c.admitted)
			}
		})
	}
}

// The policy refuses a request when the API server cannot evaluate it,
// checks each new request, and its binding denies what it refuses.
func TestTheAdmissionPolicyDeniesEveryNewRequestItCannotAllow(t *testing.T) {
	policy, binding := admissionPolicy(t)
	rules := policy.Spec.MatchConstraints.ResourceRules
	if len(rules) != 1 {
		t.Fatalf("the policy has the rules %+v, want one", rules)
	}
	cases := []struct {
		name      string
		got, want any
	}{
		{"failurePolicy", *policy.Spec.FailurePolicy, admissionregistrationv1.Fail},
		{"the operations", rules[0].Operations, []admissionregistrationv1.OperationType{admissionregistrationv1.Create}},
		{"the API groups", rules[0].APIGroups, []string{"certificates.k8s.io"}},
		{"the resources", rules[0].Resources, []string{"podcertificaterequests"}},
		{"the binding's policy", binding.Spec.PolicyName, policy.Name},
		{"the binding's actions", binding.Spec.ValidationActions, []admissionregistrationv1.ValidationAction{admissionregistrationv1.Deny}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if !reflect.DeepEqual(c.got, c.want) {
				t.Errorf("%s is %v, want %v", c.name, c.got, c.want)
			}
		})
	}
}

// operatorRole decodes the operator's ClusterRole from deploy/rbac.yaml.
func operatorRole(t *testing.T) rbacv1.ClusterRole {
	t.Helper()
	for _, document := range documents(t, "rbac.yaml") {
		var role rbacv1.ClusterRole
		if err := yaml.Unmarshal(document, &role); err == nil && role.Kind == "ClusterRole" && role.Name == "mqtt-operator" {
			return role
		}
	}
	t.Fatal("deploy/rbac.yaml has no ClusterRole mqtt-operator")
	return rbacv1.ClusterRole{}
}

// grants reports whether a rule of the role allows the verb on every
// object of the resource.
func grants(role rbacv1.ClusterRole, group, resource, verb string) bool {
	return slices.ContainsFunc(role.Rules, func(rule rbacv1.PolicyRule) bool {
		return slices.Contains(rule.APIGroups, group) && slices.Contains(rule.Resources, resource) &&
			slices.Contains(rule.Verbs, verb) && len(rule.ResourceNames) == 0
	})
}

// The operator watches, writes, and deletes the objects of each managed
// Broker, and watches and deletes the Deployment of an earlier release.
// A verb that the role lacks fails each pass with 403 on a cluster, and
// the fake API server checks no RBAC.
func TestTheOperatorsRoleCoversEachKindOfABrokersObjects(t *testing.T) {
	role := operatorRole(t)
	for _, kind := range watchedKinds {
		verbs := []string{"get", "list", "watch", "delete"}
		if slices.Contains(ownedKinds, kind) {
			verbs = append(verbs, "create", "patch")
		}
		for _, verb := range verbs {
			if !grants(role, kind.resource.Group, kind.resource.Resource, verb) {
				t.Errorf("the ClusterRole does not grant %s on %s, which the operator needs for each %s", verb, kind.resource.Resource, kind.kind)
			}
		}
	}
}
