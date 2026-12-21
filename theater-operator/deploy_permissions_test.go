package main

import (
	"io"
	"os"
	"slices"
	"testing"

	rbac "k8s.io/api/rbac/v1"
	k8syaml "k8s.io/apimachinery/pkg/util/yaml"
)

func roleRules(t *testing.T, kind, name string) []rbac.PolicyRule {
	t.Helper()
	file, err := os.Open("deploy/rbac.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	stream := k8syaml.NewYAMLOrJSONDecoder(file, 4096)
	for {
		var role rbac.ClusterRole
		err := stream.Decode(&role)
		if err == io.EOF {
			t.Fatalf("missing %s %s", kind, name)
		}
		if err != nil {
			t.Fatal(err)
		}
		if role.Kind == kind && role.Name == name {
			return role.Rules
		}
	}
}

func TestTheLeaderCanSeeEveryRoomButCannotEditTheDevices(t *testing.T) {
	permissions := map[string][]string{}
	for _, rule := range roleRules(t, "ClusterRole", leaseName) {
		for _, group := range rule.APIGroups {
			for _, resource := range rule.Resources {
				key := group + "/" + resource
				permissions[key] = append(permissions[key], rule.Verbs...)
			}
		}
	}
	if verbs := permissions["media.liken.sh/plays"]; len(verbs) != 0 {
		t.Errorf("got Play permissions %v, want none", verbs)
	}
	for resource, group := range groups {
		key := group + ".liken.sh/" + resource
		verbs := permissions[key]
		for _, verb := range []string{"get", "list", "watch"} {
			if !slices.Contains(verbs, verb) {
				t.Errorf("cannot %s %s", verb, key)
			}
		}
		if group != "theater" && len(verbs) != 3 {
			t.Errorf("want read-only access to %s, got %v", key, verbs)
		}
	}
	for _, resource := range []string{"theaters", "playercontrols", "receivers", "televisions"} {
		key := groups[resource] + ".liken.sh/" + resource + "/status"
		if !slices.Equal(permissions[key], []string{"patch"}) {
			t.Errorf("need patch access to %s, got %v", key, permissions[key])
		}
	}
}

func TestMediaCanOnlyReadTheNamedProviderLease(t *testing.T) {
	rules := roleRules(t, "Role", leaseName+"-provider")
	if len(rules) != 1 {
		t.Fatalf("expected a single rule, got %v", rules)
	}
	r := rules[0]
	if !slices.Equal(r.APIGroups, []string{"coordination.k8s.io"}) || !slices.Equal(r.Resources, []string{"leases"}) || !slices.Equal(r.ResourceNames, []string{leaseName}) || !slices.Equal(r.Verbs, []string{"list", "watch"}) {
		t.Errorf("unexpected Lease access %v", r)
	}
}
