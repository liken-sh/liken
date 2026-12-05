package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
)

// legacyObjects is a fake API server with the Secrets and the ConfigMap
// of the older release. It records each write.
type legacyObjects struct {
	mu         sync.Mutex
	secrets    map[string]map[string]string
	configMaps map[string]map[string]string
	writes     []string
	client     *apiclient.Client
}

func newLegacyObjects(t *testing.T) *legacyObjects {
	t.Helper()
	objects := &legacyObjects{secrets: map[string]map[string]string{}, configMaps: map[string]map[string]string{}}
	server := apiservertest.Start(t, http.HandlerFunc(objects.serve))
	objects.client = apiclient.New(apiservertest.Host, server.Client(), "")
	return objects
}

func (o *legacyObjects) serve(w http.ResponseWriter, r *http.Request) {
	o.mu.Lock()
	defer o.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if r.Method != http.MethodGet {
		o.writes = append(o.writes, r.Method+" "+r.URL.Path)
	}
	name := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	store := o.secrets
	if strings.Contains(r.URL.Path, "/configmaps") {
		store = o.configMaps
	}
	switch r.Method {
	case http.MethodGet:
		data, found := store[name]
		if !found {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	case http.MethodDelete:
		if _, found := store[name]; !found {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		delete(store, name)
		_, _ = w.Write([]byte(`{}`))
	case http.MethodPost, http.MethodPut:
		var written configMap
		_ = json.NewDecoder(r.Body).Decode(&written)
		store[written.Metadata.Name] = written.Data
		_, _ = w.Write([]byte(`{}`))
	}
}

func (o *legacyObjects) recorded() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.writes)
}

func secretData(values map[string]string) map[string]string {
	encoded := map[string]string{}
	for key, value := range values {
		encoded[key] = base64.StdEncoding.EncodeToString([]byte(value))
	}
	return encoded
}

func TestTheAPIDeletesOnlyTheSecretsItMinted(t *testing.T) {
	cases := []struct {
		name string
		tls  map[string]string
		want []string
	}{
		{"a Secret the API minted", map[string]string{"tls.crt": "leaf", "ca.key": "key"}, []string{
			"DELETE /api/v1/namespaces/liken-system/secrets/audio-api-tls",
			"DELETE /api/v1/namespaces/liken-system/secrets/audio-capture-server",
		}},
		{"a Secret the owner brought", map[string]string{"tls.crt": "leaf", "tls.key": "key"}, []string{
			"DELETE /api/v1/namespaces/liken-system/secrets/audio-capture-server",
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			objects := newLegacyObjects(t)
			objects.secrets[legacyTLSSecret] = secretData(c.tls)
			objects.secrets[legacyCaptureSecret] = secretData(map[string]string{"tls.crt": "leaf"})

			if err := deleteLegacySecrets(objects.client, "liken-system"); err != nil {
				t.Fatalf("deleting the Secrets: %v", err)
			}
			if got := objects.recorded(); !slices.Equal(got, c.want) {
				t.Errorf("the API wrote %q, want %q", got, c.want)
			}
		})
	}
}

func TestACleanClusterHasNoSecretToDelete(t *testing.T) {
	objects := newLegacyObjects(t)
	if err := deleteLegacySecrets(objects.client, "liken-system"); err != nil {
		t.Errorf("deleting Secrets that do not exist: %v", err)
	}
}

// For one release, the leader writes the signer's CAs where a plugin or
// a media-api of the older release reads its CA. It writes nothing when
// the ConfigMap already has them, and writes them again when someone
// deletes or edits the ConfigMap.
func TestTheOlderReleasesConfigMapFollowsTheSignersCAs(t *testing.T) {
	ca := podcertificatestest.NewCA(t, podcertificates.MLDSA87)
	objects := newLegacyObjects(t)
	publisher := &legacyCAPublisher{client: objects.client, namespace: "liken-system",
		report: func(line string) { t.Error(line) }}
	written := func() *configMap {
		objects.mu.Lock()
		defer objects.mu.Unlock()
		data, found := objects.configMaps[legacyCAConfigMap]
		if !found {
			return nil
		}
		return &configMap{Data: data}
	}

	publisher.publish(ca.Trusted)
	publisher.observe(written())
	publisher.publish(ca.Trusted)
	objects.mu.Lock()
	delete(objects.configMaps, legacyCAConfigMap)
	objects.mu.Unlock()
	publisher.observe(nil)
	objects.mu.Lock()
	objects.configMaps[legacyCAConfigMap] = map[string]string{legacyCAKey: "edited"}
	objects.mu.Unlock()
	publisher.observe(written())

	want := []string{
		"POST /api/v1/namespaces/liken-system/configmaps",
		"POST /api/v1/namespaces/liken-system/configmaps",
		"PUT /api/v1/namespaces/liken-system/configmaps/audio-api-ca",
	}
	if got := objects.recorded(); !slices.Equal(got, want) {
		t.Errorf("the API wrote %q, want %q", got, want)
	}
	if got := written().Data[legacyCAKey]; got != string(ca.Trust()) {
		t.Errorf("the ConfigMap's ca.crt is %q, want the signer's CAs", got)
	}
}
