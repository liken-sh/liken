package main

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"testing"

	"github.com/liken-sh/liken/mqtt-operator/mqtt"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// trustServer serves ClusterTrustBundles and records the query of each
// request.
type trustServer struct {
	bundles  map[string]string
	requests []string
}

func (s *trustServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.requests = append(s.requests, r.URL.RequestURI())
	bundle := func(pem string) map[string]any {
		return map[string]any{"spec": map[string]string{"trustBundle": pem}}
	}
	if name := r.URL.Path[len(clusterTrustBundlesPath):]; name != "" {
		pem, found := s.bundles[name[1:]]
		if !found {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(bundle(pem))
		return
	}
	var items []map[string]any
	for _, name := range slices.Sorted(maps.Keys(s.bundles)) {
		items = append(items, bundle(s.bundles[name]))
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
}

// The operator reads the CA of a Broker from the API server: one bundle
// by name, or every bundle of the signer that matches the selector.
func TestTheOperatorReadsTheBrokersCAFromTheAPIServer(t *testing.T) {
	first, second := newBusAuthority(t), newBusAuthority(t)
	cases := []struct {
		name    string
		trust   mqtt.TrustBundle
		request string
		certs   int
	}{
		{
			name:    "by name",
			trust:   mqtt.TrustBundle{Name: "bus-ca"},
			request: clusterTrustBundlesPath + "/bus-ca",
			certs:   1,
		},
		{
			name:    "by signer and labels",
			trust:   *managedTrust(),
			request: clusterTrustBundlesPath + "?fieldSelector=spec.signerName%3Dmqtt.liken.sh%2Fclient&labelSelector=mqtt.liken.sh%2Fclient-ca%3Dtrue",
			certs:   2,
		},
	}
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			server := &trustServer{bundles: map[string]string{"bus-ca": string(first.pem), "next-ca": string(second.pem)}}
			media := &operator{client: testAPIClient(t, server)}

			pool, err := media.trustRoots(&each.trust)()

			mustSucceed(t, err)
			mustMatchAll(t, server.requests, []string{each.request})
			//nolint:staticcheck // Subjects is the only way to count a pool's CAs.
			mustMatch(t, len(pool.Subjects()), each.certs)
		})
	}
}

// A Broker with no trustBundle is checked against the CAs of the
// operator's image, and the operator reads nothing.
func TestABrokerWithNoTrustBundleUsesTheImagesCAs(t *testing.T) {
	server := &trustServer{}
	media := &operator{client: testAPIClient(t, server)}

	pool, err := media.trustRoots(nil)()

	mustSucceed(t, err)
	mustMatch(t, pool == nil, true)
	mustMatch(t, len(server.requests), 0)
}

func TestAMissingTrustBundleIsAnError(t *testing.T) {
	media := &operator{client: testAPIClient(t, &trustServer{})}

	_, err := media.trustRoots(&mqtt.TrustBundle{Name: "bus-ca"})()

	mustFail(t, err)
}

// The operator selects bundles as the kubelet does for a
// clusterTrustBundle projection: a signer with no label selector selects
// none, a label selector has no effect without a signer, and an empty
// label selector selects every bundle of the signer.
func TestTheOperatorSelectsBundlesAsTheKubeletDoes(t *testing.T) {
	first, second := newBusAuthority(t), newBusAuthority(t)
	cases := []struct {
		name     string
		trust    mqtt.TrustBundle
		requests []string
		certs    int
	}{
		{
			name:  "a signer with no label selector",
			trust: mqtt.TrustBundle{SignerName: mqtt.SignerName},
		},
		{
			name:  "a label selector with no signer",
			trust: mqtt.TrustBundle{LabelSelector: &metav1.LabelSelector{}},
		},
		{
			name:     "a signer with an empty label selector",
			trust:    mqtt.TrustBundle{SignerName: mqtt.SignerName, LabelSelector: &metav1.LabelSelector{}},
			requests: []string{clusterTrustBundlesPath + "?fieldSelector=spec.signerName%3Dmqtt.liken.sh%2Fclient"},
			certs:    2,
		},
	}
	for _, each := range cases {
		t.Run(each.name, func(t *testing.T) {
			server := &trustServer{bundles: map[string]string{"bus-ca": string(first.pem), "next-ca": string(second.pem)}}
			media := &operator{client: testAPIClient(t, server)}

			pool, err := media.trustRoots(&each.trust)()

			mustMatchAll(t, server.requests, each.requests)
			if each.certs == 0 {
				mustFail(t, err)
				return
			}
			mustSucceed(t, err)
			//nolint:staticcheck // Subjects is the only way to count a pool's CAs.
			mustMatch(t, len(pool.Subjects()), each.certs)
		})
	}
}
