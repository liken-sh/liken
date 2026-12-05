package main

// These tests run the API's watches through client-go's reflector: the
// watch of the ConfigMap that holds the cluster's client CA, and the
// watch of the CA's Secret.

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// namedObject returns an object with only the fields that the watch
// reads.
func namedObject(kind, name, version string) map[string]any {
	return map[string]any{
		"apiVersion": "v1",
		"kind":       kind,
		"metadata":   map[string]any{"name": name, "namespace": "liken-system", "resourceVersion": version},
	}
}

func objectEvent(t *testing.T, event, kind, name, version string) string {
	t.Helper()
	return encode(t, map[string]any{"type": event, "object": namedObject(kind, name, version)})
}

func authorityConfigMap(caPEM []byte, version string) map[string]any {
	object := namedObject("ConfigMap", clientCAConfigMap, version)
	object["metadata"].(map[string]any)["namespace"] = clientCANamespace
	object["data"] = map[string]any{clientCAKey: string(caPEM)}
	return object
}

// A change to the client CA ConfigMap reloads the CA pool, so a
// rotation takes effect without a restart. The pool is built from the
// object that the watch delivers, and the API makes no GET of its own.
func TestARotatedClientAuthorityIsLoadedWhenTheWatchReportsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first, second := newClientAuthority(t), newClientAuthority(t)
		configMaps := newWatchServer(configMapsPath(clientCANamespace), "v1", "ConfigMap",
			[]string{encode(t, []any{authorityConfigMap(first.certPEM, "1")})},
			[]string{pause, encode(t, map[string]any{"type": "MODIFIED", "object": authorityConfigMap(second.certPEM, "2")}), holdOpen})
		var reads atomic.Int64
		others := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, configMapsPath(clientCANamespace)) {
				reads.Add(1)
			}
			http.NotFound(w, r)
		})
		api := apiservertest.Start(t, serveCollections(t, others, configMaps))
		anchors := &clientAnchors{}

		followClientAuthority(t.Context(), dynamicClient(t, api), anchors, func(error) {})
		synctest.Wait()
		if !verifiesAgainst(t, anchors, first) {
			t.Error("the first authority's leaf does not verify against the pool")
		}

		configMaps.release()
		synctest.Wait()
		if !verifiesAgainst(t, anchors, second) {
			t.Error("the rotated authority's leaf does not verify against the pool")
		}
		if got := reads.Load(); got != 0 {
			t.Errorf("the API read the ConfigMap %d times, want 0", got)
		}
	})
}

// When the client CA ConfigMap does not exist, adopt returns an error
// and keeps the CA pool it had.
func TestAnAbsentClientAuthorityKeepsThePool(t *testing.T) {
	authority := newClientAuthority(t)
	anchors := &clientAnchors{}
	if err := anchors.adopt(&configMap{Data: map[string]string{clientCAKey: string(authority.certPEM)}}); err != nil {
		t.Fatalf("adopting the first authority: %v", err)
	}
	if err := anchors.adopt(nil); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("adopt(nil) = %v, want an error that says the ConfigMap does not exist", err)
	}
	if !verifiesAgainst(t, anchors, authority) {
		t.Error("the pool lost the authority it had, want it kept")
	}
}
