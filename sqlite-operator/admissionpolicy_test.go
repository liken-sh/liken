package main

import (
	"bytes"
	"testing"

	admission "k8s.io/api/admissionregistration/v1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	attributes "k8s.io/apiserver/pkg/admission"
	"k8s.io/apiserver/pkg/admission/plugin/cel"
	"k8s.io/apiserver/pkg/admission/plugin/webhook/matchconditions"
	celconfig "k8s.io/apiserver/pkg/apis/cel"
	"k8s.io/apiserver/pkg/authentication/user"
	"k8s.io/apiserver/pkg/cel/environment"
	"sigs.k8s.io/yaml"

	"github.com/liken-sh/liken/sqlite-operator/sqlite"
)

// rules evaluates a ValidatingAdmissionPolicy with the code of the API server.
type rules struct {
	conditions, validations cel.ConditionEvaluator
}

func policyOf(t *testing.T, name string) rules {
	t.Helper()
	var spec *admission.ValidatingAdmissionPolicySpec
	bound := false
	for _, doc := range bytes.Split(manifestData(t, "admission-policy"), []byte("\n---\n")) {
		var p admission.ValidatingAdmissionPolicy
		var b admission.ValidatingAdmissionPolicyBinding
		if yaml.UnmarshalStrict(doc, &p) == nil && p.Kind == "ValidatingAdmissionPolicy" && p.Name == name {
			spec = &p.Spec
		}
		if yaml.UnmarshalStrict(doc, &b) == nil && b.Spec.PolicyName == name {
			bound = true
			equal(t, b.Spec.ValidationActions, []admission.ValidationAction{admission.Deny})
		}
	}
	equal(t, spec != nil && bound, true)
	equal(t, *spec.FailurePolicy, admission.Fail)

	compiler, err := cel.NewCompositedCompiler(environment.MustBaseEnvSet(environment.DefaultCompatibilityVersion()))
	check(t, err)
	declared := cel.OptionalVariableDeclarations{HasAuthorizer: true}
	// One type serves for both kinds, because each expression gives a bool.
	accessors := func(count int, expression func(int) string) (all []cel.ExpressionAccessor) {
		for i := range count {
			all = append(all, &matchconditions.MatchCondition{Name: "one", Expression: expression(i)})
		}
		return all
	}
	conditions := accessors(len(spec.MatchConditions), func(i int) string { return spec.MatchConditions[i].Expression })
	validations := accessors(len(spec.Validations), func(i int) string { return spec.Validations[i].Expression })
	p := rules{
		compiler.CompileCondition(conditions, declared, environment.NewExpressions),
		compiler.CompileCondition(validations, declared, environment.NewExpressions),
	}
	for _, evaluator := range []cel.ConditionEvaluator{p.conditions, p.validations} {
		equal(t, len(evaluator.CompilationErrors()), 0)
	}
	return p
}

// allTrue reports whether every expression is true.
func allTrue(t *testing.T, evaluator cel.ConditionEvaluator, a *attributes.VersionedAttributes) bool {
	t.Helper()
	results, _, err := evaluator.ForInput(t.Context(), a, cel.CreateAdmissionRequest(a, meta.GroupVersionResource{}, meta.GroupVersionKind{}),
		cel.OptionalVariableBindings{}, nil, celconfig.RuntimeCELCostBudget)
	check(t, err)
	all := true
	for _, r := range results {
		check(t, r.Error)
		all = all && r.EvalResult.Value() == true
	}
	return all
}

func (p rules) judge(t *testing.T, object runtime.Object, who user.Info) (matches, allowed bool) {
	t.Helper()
	a := &attributes.VersionedAttributes{
		Attributes:      attributes.NewAttributesRecord(object, nil, schema.GroupVersionKind{}, "test", "", schema.GroupVersionResource{}, "", attributes.Create, nil, false, who),
		VersionedObject: attributes.NewLazyObject(object),
	}
	if !allTrue(t, p.conditions, a) {
		return false, true
	}
	return true, allTrue(t, p.validations, a)
}

func TestNoSubPathOfACopy(t *testing.T) {
	p := policyOf(t, "sqlite-volumes-without-subpath")
	mount := func(name, subPath, expr string) []core.VolumeMount {
		return []core.VolumeMount{{Name: "other", SubPath: "a"}, {Name: name, MountPath: "/data", SubPath: subPath, SubPathExpr: expr}}
	}
	volumes := []core.Volume{
		{Name: "other", VolumeSource: core.VolumeSource{EmptyDir: &core.EmptyDirVolumeSource{}}},
		{Name: "foreign", VolumeSource: core.VolumeSource{CSI: &core.CSIVolumeSource{Driver: "example.com"}}},
		{Name: "db", VolumeSource: core.VolumeSource{CSI: &core.CSIVolumeSource{Driver: driverName}}},
	}
	in := func(m []core.VolumeMount) []core.Container {
		return []core.Container{{Name: "none"}, {Name: "app", VolumeMounts: m}}
	}
	debug := func(m []core.VolumeMount) []core.EphemeralContainer {
		return []core.EphemeralContainer{{EphemeralContainerCommon: core.EphemeralContainerCommon{VolumeMounts: m}}}
	}
	for _, tc := range []struct {
		name             string
		spec             core.PodSpec
		matches, allowed bool
	}{
		{"no volume", core.PodSpec{Containers: in(nil)}, false, true},
		{"no copy", core.PodSpec{Volumes: volumes[:2], Containers: in(mount("foreign", "file", ""))}, false, true},
		{"the whole copy", core.PodSpec{Volumes: volumes, Containers: in(mount("db", "", ""))}, true, true},
		{"subPath of another volume", core.PodSpec{Volumes: volumes, Containers: in(mount("foreign", "file", ""))}, true, true},
		{"subPath", core.PodSpec{Volumes: volumes, Containers: in(mount("db", "database.sqlite", ""))}, true, false},
		{"subPathExpr", core.PodSpec{Volumes: volumes, Containers: in(mount("db", "", "$(FILE)"))}, true, false},
		{"an init container", core.PodSpec{Volumes: volumes, Containers: in(nil), InitContainers: in(mount("db", "database.sqlite", ""))}, true, false},
		{"a good init container", core.PodSpec{Volumes: volumes, Containers: in(nil), InitContainers: in(mount("db", "", ""))}, true, true},
		{"an ephemeral container", core.PodSpec{Volumes: volumes, Containers: in(nil), EphemeralContainers: debug(mount("db", "", "$(FILE)"))}, true, false},
		{"a good ephemeral container", core.PodSpec{Volumes: volumes, Containers: in(nil), EphemeralContainers: debug(mount("db", "", ""))}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			matches, allowed := p.judge(t, &core.Pod{Spec: tc.spec}, &user.DefaultInfo{})
			equal(t, matches, tc.matches)
			equal(t, allowed, tc.allowed)
		})
	}
}

func TestAnAgentReportsOnlyForItsNode(t *testing.T) {
	p := policyOf(t, "sqlite-copies-of-the-node")
	object, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&sqlite.DatabaseCopy{Spec: sqlite.DatabaseCopySpec{Node: "a"}})
	check(t, err)
	const agent = "system:serviceaccount:liken-system:" + nodeAccount
	on := func(nodes ...string) map[string][]string {
		return map[string][]string{"authentication.kubernetes.io/node-name": nodes}
	}
	for _, tc := range []struct {
		name             string
		who              user.DefaultInfo
		matches, allowed bool
	}{
		{"its own node", user.DefaultInfo{Name: agent, Extra: on("a")}, true, true},
		{"another node", user.DefaultInfo{Name: agent, Extra: on("b")}, true, false},
		{"no node", user.DefaultInfo{Name: agent, Extra: map[string][]string{"example.com/x": {"a"}}}, true, false},
		{"nothing about the token", user.DefaultInfo{Name: agent}, true, false},
		{"a person", user.DefaultInfo{Name: "someone"}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			matches, allowed := p.judge(t, &unstructured.Unstructured{Object: object}, &tc.who)
			equal(t, matches, tc.matches)
			equal(t, allowed, tc.allowed)
		})
	}
}
