package main

import (
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
)

// A capture must find a trusted API and a ready pod before opening a
// local port. Exercise discovery over the same REST client the CLI uses.
func captureCluster(t *testing.T, refused string) fakeGetter {
	t.Helper()
	lists := map[string]any{
		"/apis/apps/v1/deployments":                         []any{labeledDeployment("operator:another-build")},
		"/apis/certificates.k8s.io/v1/clustertrustbundles":  []any{bundle("current", signerName, caPEM(t))},
		"/api/v1/namespaces/" + operatorNamespace + "/pods": []any{apiPod("starting", false)},
	}
	config := apiservertest.Start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		items, ok := lists[r.URL.Path]
		if !ok {
			t.Errorf("unexpected API path %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if refused != "" && strings.HasSuffix(r.URL.Path, "/"+refused) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{"items": items}); err != nil {
			t.Error(err)
		}
	})).Config()
	config.BearerToken = "fixture"
	return fakeGetter{config: config, loader: fakeLoader{namespace: "media"}}
}

func TestCaptureDiscoveryStopsBeforeOpeningAPort(t *testing.T) {
	for _, tc := range []struct {
		name, refused, problem string
		force                  bool
	}{
		{"starting", "", "no Ready", false},
		{"forced capture still needs a pod", "", "no Ready", true},
		{"bundles unreadable", "clustertrustbundles", "forbidden", false},
		{"pods unreadable", "pods", "forbidden", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var media, warnings strings.Builder
			err := runCapture(t.Context(), captureCluster(t, tc.refused), captureOptions{Name: "studio", Format: "mp4", Force: tc.force}, &media, &warnings)
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.problem)) {
				t.Fatalf("got %v, want %q", err, tc.problem)
			}
			if media.Len() != 0 || strings.Contains(warnings.String(), "another-build") == tc.force {
				t.Errorf("media %q, warnings %q", media.String(), warnings.String())
			}
		})
	}
}

func TestCompletionUsesTheSelectedContextUntilOverridden(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config")
	data := `apiVersion: v1
kind: Config
current-context: first
contexts:
- name: first
  context: {cluster: test, namespace: default}
- name: second
  context: {cluster: test, namespace: media}
clusters:
- name: test
  cluster: {server: https://api.example}
`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ namespace, want string }{{"", "media"}, {"custom", "custom"}} {
		t.Run(tc.want, func(t *testing.T) {
			parse := parseCompletionArgs([]string{"--kubeconfig", path, "--context", "second"})
			parse.namespace = tc.namespace
			_, got, err := kubeClientFactory(parse)
			if err != nil || got != tc.want {
				t.Fatalf("got %q, %v, want %q", got, err, tc.want)
			}
		})
	}
}

func TestNoCaptureWithMissingFiles(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "absent")
	_, err := bearerToken(&rest.Config{BearerTokenFile: missing})
	if !os.IsNotExist(err) {
		t.Errorf("token file error = %v", err)
	}
	_, err = clientCertificate(&rest.Config{TLSClientConfig: rest.TLSClientConfig{CAFile: missing}})
	if err == nil {
		t.Error("accepted unreadable CA")
	}
}

func TestInvalidCaptureTargetsProduceNoStream(t *testing.T) {
	for _, tc := range []struct{ format, base string }{{"other", "https://example.test"}, {"mp4", "://invalid"}, {"mp4", "unsupported://example.test"}} {
		t.Run(tc.base, func(t *testing.T) {
			target := captureTarget{Namespace: "media", Name: "studio", Format: tc.format}
			if err := streamCapture(t.Context(), &http.Client{}, tc.base, "", target, io.Discard); err == nil {
				t.Error("expected a request error")
			}
		})
	}
}

func TestCompletionKeepsAnUnavailablePlayerListEmpty(t *testing.T) {
	server := apiservertest.Start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "not allowed", http.StatusForbidden) }))
	list := newPlayerLister(t.Context(), func(completionParse) (dynamic.Interface, string, error) {
		client, err := dynamic.NewForConfig(server.Config())
		return client, "media", err
	})
	if names := list(completionParse{}); names != nil {
		t.Errorf("unexpected suggestions %v", names)
	}
}

func TestCompletionDoesNotUseAnotherContextWhenTheSelectedConfigIsMissing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing")
	if _, _, err := kubeClientFactory(completionParse{kubeconfig: path}); err == nil {
		t.Error("resolved namespace for a missing kubeconfig")
	}
}

func TestCaptureSkipsPodsWithNoConditions(t *testing.T) {
	if podReady(corev1.Pod{}) {
		t.Error("pod without a Ready condition was eligible for capture")
	}
}

func TestCaptureReportsAnEmptyDeployment(t *testing.T) {
	deployment := labeledDeployment("operator:dev")
	deployment.Spec.Template.Spec.Containers = nil
	if _, err := operatorVersion(t.Context(), fake.NewSimpleClientset(deployment)); err == nil || !strings.Contains(err.Error(), "no containers") {
		t.Fatalf("operatorVersion returned %v", err)
	}
}

func TestCapturePresentsTheConfiguredCertificate(t *testing.T) {
	cert, key := clientKeyPairPEM(t)
	accessor, err := clientCertificate(&rest.Config{TLSClientConfig: rest.TLSClientConfig{CertData: cert, KeyData: key}})
	if err != nil {
		t.Fatal(err)
	}
	transport := captureClient(nil, accessor).Transport.(*http.Transport)
	leaf, err := transport.TLSClientConfig.GetClientCertificate(&tls.CertificateRequestInfo{})
	if err != nil || len(leaf.Certificate) == 0 {
		t.Fatalf("no client leaf, error %v", err)
	}
}
