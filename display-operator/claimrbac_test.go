package main

import (
	"io"
	"os"
	"slices"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apimachinery/pkg/util/yaml"
)

func operatorRole(t *testing.T) rbacv1.ClusterRole {
	t.Helper()
	file, err := os.Open("deploy/rbac.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	decoder := yaml.NewYAMLToJSONDecoder(file)
	for {
		var role rbacv1.ClusterRole
		err := decoder.Decode(&role)
		if err == io.EOF {
			t.Fatal("deploy/rbac.yaml has no display-operator ClusterRole")
		}
		if err != nil {
			t.Fatal(err)
		}
		if role.Kind == "ClusterRole" && role.Name == "display-operator" {
			return role
		}
	}
}

func resourceVerbs(role rbacv1.ClusterRole, resource string) []string {
	verbs := sets.New[string]()
	for _, rule := range role.Rules {
		groups := sets.New(rule.APIGroups...)
		resources := sets.New(rule.Resources...)
		if groups.HasAny("resource.k8s.io", "*") && resources.HasAny(resource, "*") {
			verbs.Insert(rule.Verbs...)
		}
	}
	return sets.List(verbs)
}

func TestTheOperatorCanOnlyGetAndListResourceClaims(t *testing.T) {
	got := resourceVerbs(operatorRole(t), "resourceclaims")
	if !slices.Equal(got, []string{"get", "list"}) {
		t.Errorf("display-operator grants %v on ResourceClaims, want only get and list", got)
	}
}

func TestOperatorResourceSliceVerbs(t *testing.T) {
	got := resourceVerbs(operatorRole(t), "resourceslices")
	want := []string{"create", "get", "list", "update", "watch"}
	if !slices.Equal(got, want) {
		t.Errorf("display-operator grants %v on ResourceSlices, want %v", got, want)
	}
}
