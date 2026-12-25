package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/client-go/kubernetes"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

func TestTheClusterOfTheKubeconfig(t *testing.T) {
	for _, tc := range []struct{ name, server, wrong string }{
		{"a cluster", "https://lab.example", ""},
		{"an address that is none", "https://lab.example:port", "host must be a URL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := filepath.Join(t.TempDir(), "config")
			check(t, os.WriteFile(config, []byte(`{"apiVersion":"v1","kind":"Config","clusters":[{"name":"lab","cluster":{"server":"`+tc.server+`"}}],
				"contexts":[{"name":"lab","context":{"cluster":"lab","namespace":"films"}}],"current-context":"lab"}`), 0o600))
			flags := genericclioptions.NewConfigFlags(true)
			*flags.KubeConfig = config
			c, err := connect(flags)
			if tc.wrong != "" {
				failsWith(t, err, tc.wrong)
				return
			}
			check(t, err)
			if c.namespace != "films" || c.exec == nil {
				t.Errorf("the cluster is %+v", c)
			}
		})
	}
}

func TestTheVersionOfTheOperator(t *testing.T) {
	deployment := func(images ...string) appsv1.Deployment {
		var d appsv1.Deployment
		for _, image := range images {
			d.Spec.Template.Spec.Containers = append(d.Spec.Template.Spec.Containers, corev1.Container{Image: image})
		}
		return d
	}
	for _, tc := range []struct {
		name        string
		deployments []appsv1.Deployment
		want, wrong string
	}{
		{"a tag", []appsv1.Deployment{deployment("ghcr.io/liken-sh/sqlite-operator:2026.12.24-001")}, "2026.12.24-001", ""},
		{"a tag and a digest", []appsv1.Deployment{deployment("ghcr.io/liken-sh/sqlite-operator:2026.12.24-001@sha256:00ff")}, "2026.12.24-001", ""},
		{"no tag", []appsv1.Deployment{deployment("registry.example:5000/sqlite-operator")}, "", ""},
		{"not installed", nil, "", "no Deployment has the label"},
		{"no container", []appsv1.Deployment{deployment()}, "", "has no container"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := apiservertest.Start(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(appsv1.DeploymentList{TypeMeta: metav1.TypeMeta{APIVersion: "apps/v1", Kind: "DeploymentList"}, Items: tc.deployments})
			}))
			clientset, err := kubernetes.NewForConfig(server.Config())
			check(t, err)
			got, err := operatorVersion(t.Context(), clientset)
			if tc.wrong != "" {
				failsWith(t, err, tc.wrong)
			} else if err != nil || got != tc.want {
				t.Errorf("got %q and %v, want %q", got, err, tc.want)
			}
		})
	}
}

// TestAPersonWithFewPermissions cannot read the version, and cannot list the
// keepers.
func TestAPersonWithFewPermissions(t *testing.T) {
	w := newWorld(t)
	dir, _ := w.copy("")
	w.keeper("node-1", true, dir)
	w.forbidVersion = true
	out, said, err := w.run("", "query", "progress", "SELECT 1 AS a")
	check(t, err)
	if out != "A\n1\n" || !strings.Contains(said, "reading the operator version") {
		t.Errorf("the plugin printed %q, and said %q", out, said)
	}
	w.forbidPods = "example"
	for _, verb := range [][]string{{"query", "progress", "SELECT 1"}, {"backup", "progress"}, {"lost", "progress"}} {
		_, _, err := w.run("", verb...)
		failsWith(t, err, "listing the keepers", `User "ada" cannot list resource "pods"`)
	}
}
