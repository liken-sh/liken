package main

// The part of the fake cluster that a client of the broker reads and
// writes: the Broker that the operator names, the ServiceAccounts and
// RoleBindings of its client pods, and the ClusterTrustBundles of the
// broker's CA.

import (
	"encoding/json"
	"maps"
	"net/http"
	"path"
	"slices"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/mqtt-operator/mqtt"
)

// The paths of the collections the operator watches.
const (
	testBrokersPath        = "/apis/mqtt.liken.sh/v1alpha1/namespaces/liken-system/brokers"
	serviceAccountsAllPath = "/api/v1/serviceaccounts"
	roleBindingsAllPath    = "/apis/" + rbacAPIVersion + "/rolebindings"
)

// A trust bundle that the fake serves, with what a list selects it by.
type fakeTrustBundle struct {
	signer string
	labels map[string]string
	pem    string
}

type fakeBusClients struct {
	// The Brokers in liken-system, by name. The fake starts with the
	// Broker bus in plaintext, the state of most tests.
	brokers  map[string]*mqtt.Broker
	accounts map[string]*ServiceAccount
	bindings map[string]*RoleBinding
	bundles  map[string]fakeTrustBundle
}

func newFakeBusClients() fakeBusClients {
	return fakeBusClients{
		brokers: map[string]*mqtt.Broker{"bus": {
			ObjectMeta: metav1.ObjectMeta{Namespace: "liken-system", Name: "bus"},
			Status:     mqtt.BrokerStatus{Address: testBusAddress},
		}},
		accounts: map[string]*ServiceAccount{},
		bindings: map[string]*RoleBinding{},
		bundles:  map[string]fakeTrustBundle{},
	}
}

// serve answers a request about one of the kinds, and reports whether it
// did.
func (f *fakeBusClients) serve(w http.ResponseWriter, r *http.Request) bool {
	name := path.Base(r.URL.Path)
	switch {
	case r.URL.Path == testBrokersPath:
		list := struct {
			Metadata ListMeta      `json:"metadata"`
			Items    []mqtt.Broker `json:"items"`
		}{Metadata: ListMeta{ResourceVersion: "1"}}
		selected := strings.TrimPrefix(r.URL.Query().Get("fieldSelector"), "metadata.name=")
		for _, key := range slices.Sorted(maps.Keys(f.brokers)) {
			if selected == "" || selected == key {
				list.Items = append(list.Items, *f.brokers[key])
			}
		}
		_ = json.NewEncoder(w).Encode(list)
	case r.URL.Path == serviceAccountsAllPath:
		answerSelected(w, r, f.accounts, func(held *ServiceAccount) map[string]string { return held.Metadata.Labels })
	case r.URL.Path == roleBindingsAllPath:
		answerSelected(w, r, f.bindings, func(held *RoleBinding) map[string]string { return held.Metadata.Labels })
	case strings.Contains(r.URL.Path, "/serviceaccounts"):
		serveNamed(w, r, f.accounts, name, func(held *ServiceAccount) *ObjectMeta { return &held.Metadata })
	case strings.Contains(r.URL.Path, "/rolebindings"):
		serveNamed(w, r, f.bindings, name, func(held *RoleBinding) *ObjectMeta { return &held.Metadata })
	case strings.HasPrefix(r.URL.Path, clusterTrustBundlesPath):
		f.serveBundles(w, r, name)
	default:
		return false
	}
	return true
}

// serveNamed reads one object by namespace and name, and creates one,
// with a conflict for a name that is taken.
func serveNamed[T any](w http.ResponseWriter, r *http.Request, held map[string]*T, name string, meta func(*T) *ObjectMeta) {
	namespace := namespaceOf(r.URL.Path)
	if r.Method != http.MethodPost {
		answer(w, held[namespace+"/"+name])
		return
	}
	created := new(T)
	_ = json.NewDecoder(r.Body).Decode(created)
	key := namespace + "/" + meta(created).Name
	if held[key] != nil {
		w.WriteHeader(http.StatusConflict)
		return
	}
	held[key] = created
	_ = json.NewEncoder(w).Encode(created)
}

func (f *fakeBusClients) serveBundles(w http.ResponseWriter, r *http.Request, name string) {
	encode := func(bundle fakeTrustBundle) clusterTrustBundle {
		var answer clusterTrustBundle
		answer.Spec.TrustBundle = bundle.pem
		return answer
	}
	if r.URL.Path != clusterTrustBundlesPath {
		bundle, found := f.bundles[name]
		if !found {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(encode(bundle))
		return
	}
	signer := strings.TrimPrefix(r.URL.Query().Get("fieldSelector"), "spec.signerName=")
	list := clusterTrustBundleList{}
	for _, key := range slices.Sorted(maps.Keys(f.bundles)) {
		bundle := f.bundles[key]
		if bundle.signer == signer && selectsLabels(r.URL.Query().Get("labelSelector"), bundle.labels) {
			list.Items = append(list.Items, encode(bundle))
		}
	}
	_ = json.NewEncoder(w).Encode(list)
}
