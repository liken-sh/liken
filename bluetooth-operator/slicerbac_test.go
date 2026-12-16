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
			t.Fatal("deploy/rbac.yaml has no bluetooth-operator ClusterRole")
		}
		if err != nil {
			t.Fatal(err)
		}
		if role.Kind == "ClusterRole" && role.Name == "bluetooth-operator" {
			return role
		}
	}
}

func sliceVerbs(role rbacv1.ClusterRole) []string {
	verbs := sets.New[string]()
	for _, rule := range role.Rules {
		groups := sets.New(rule.APIGroups...)
		resources := sets.New(rule.Resources...)
		if groups.HasAny("resource.k8s.io", "*") && resources.HasAny("resourceslices", "*") {
			verbs.Insert(rule.Verbs...)
		}
	}
	return sets.List(verbs)
}

func TestOperatorResourceSliceVerbs(t *testing.T) {
	want := []string{"create", "delete", "get", "list", "update", "watch"}
	if got := sliceVerbs(operatorRole(t)); !slices.Equal(got, want) {
		t.Errorf("bluetooth-operator grants %v on ResourceSlices, want %v", got, want)
	}
}
