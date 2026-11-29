package main

// What these tests read: each verb that patches a Library, run whole from
// the kube flags to the request the API server receives.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

// A RESTClientGetter that reaches a fake API server and names the
// namespace the kube flags would.
type fakeGetter struct {
	config    *rest.Config
	err       error
	namespace string
}

func (g fakeGetter) ToRESTConfig() (*rest.Config, error) { return g.config, g.err }

func (g fakeGetter) ToDiscoveryClient() (discovery.CachedDiscoveryInterface, error) {
	return nil, errors.New("the verbs read no discovery")
}

func (g fakeGetter) ToRESTMapper() (meta.RESTMapper, error) {
	return nil, errors.New("the verbs read no REST mapper")
}

func (g fakeGetter) ToRawKubeConfigLoader() clientcmd.ClientConfig {
	config := clientcmdapi.NewConfig()
	config.Contexts["test"] = &clientcmdapi.Context{Cluster: "test", Namespace: g.namespace}
	config.Clusters["test"] = &clientcmdapi.Cluster{Server: "https://" + apiservertest.Host}
	config.CurrentContext = "test"
	return clientcmd.NewNonInteractiveClientConfig(*config, "test", &clientcmd.ConfigOverrides{}, nil)
}

// The API server a verb talks to: one operator Deployment at the CLI's own
// version, and one Library, whose patches it records.
type verbServer struct {
	mu      sync.Mutex
	patches map[string]string
}

func (s *verbServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.URL.Path == "/apis/apps/v1/deployments":
		_, _ = io.WriteString(w, `{"kind":"DeploymentList","apiVersion":"apps/v1","items":[{"spec":{"template":{"spec":`+
			`{"containers":[{"name":"operator","image":"ghcr.io/liken-sh/library-operator:`+version+`"}]}}}}]}`)
	case r.Method == http.MethodPatch:
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.patches[r.URL.Path] = string(body)
		s.mu.Unlock()
		_, _ = io.WriteString(w, `{"apiVersion":"library.liken.sh/v1alpha1","kind":"Library",`+
			`"metadata":{"name":"movies","namespace":"media"}}`)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func TestEachVerbPatchesTheLibraryInTheFlagsNamespace(t *testing.T) {
	cases := []struct {
		name string
		run  func(context.Context, fakeGetter, io.Writer) error
		// The map of the spec the verb writes, and the key it sets there.
		field, key string
	}{
		{name: "rescan", field: "refresh", key: walkRefreshKey, run: func(ctx context.Context, getter fakeGetter, stderr io.Writer) error {
			return runRescan(ctx, getter, rescanOptions{Name: "movies"}, false, stderr)
		}},
		{name: "reenrich", field: "refresh", key: "overview", run: func(ctx context.Context, getter fakeGetter, stderr io.Writer) error {
			return runReenrich(ctx, getter, reenrichOptions{Name: "movies", Only: "overview"}, stderr)
		}},
		{name: "retry", field: "retry", key: "overview", run: func(ctx context.Context, getter fakeGetter, stderr io.Writer) error {
			return runRetry(ctx, getter, retryOptions{Name: "movies", Only: "overview"}, stderr)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			api := &verbServer{patches: map[string]string{}}
			server := apiservertest.Start(t, api)
			var stderr strings.Builder

			err := c.run(t.Context(), fakeGetter{config: server.Config(), namespace: "media"}, &stderr)

			if err != nil {
				t.Fatal(err)
			}
			patch, held := api.patches["/apis/library.liken.sh/v1alpha1/namespaces/media/libraries/movies"]
			if !held {
				t.Fatalf("patches = %v, want the Library in the namespace the flags name", api.patches)
			}
			var body map[string]map[string]map[string]any
			if err := json.Unmarshal([]byte(patch), &body); err != nil {
				t.Fatal(err)
			}
			if _, set := body["spec"][c.field][c.key]; !set {
				t.Errorf("patch = %s, want spec.%s[%s] set", patch, c.field, c.key)
			}
			if stderr.Len() != 0 {
				t.Errorf("stderr = %q, want nothing at a matched version", stderr.String())
			}
		})
	}
}

// Kube flags that build no configuration end each verb with that error,
// before any request.
func TestEachVerbReportsKubeFlagsThatBuildNoConfiguration(t *testing.T) {
	refused := fakeGetter{err: errors.New("no kubeconfig names a cluster")}
	cases := []struct {
		name string
		run  func() error
	}{
		{name: "rescan", run: func() error {
			return runRescan(context.Background(), refused, rescanOptions{Name: "movies"}, false, io.Discard)
		}},
		{name: "reenrich", run: func() error {
			return runReenrich(context.Background(), refused, reenrichOptions{Name: "movies"}, io.Discard)
		}},
		{name: "retry", run: func() error {
			return runRetry(context.Background(), refused, retryOptions{Name: "movies"}, io.Discard)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := c.run(); err == nil || !strings.Contains(err.Error(), "no kubeconfig") {
				t.Errorf("err = %v, want the flags' error", err)
			}
		})
	}
}
