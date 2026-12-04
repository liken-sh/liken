package main

// The operator selects the broker's CA bundles as the kubelet selects them
// for a clusterTrustBundle projection, so the operator trusts the same CAs
// as the pods it creates.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/liken-sh/liken/kubernetes/apiclient"
)

func TestTheOperatorSelectsTheCABundlesAsTheKubeletDoes(t *testing.T) {
	signer := mqttClientSigner
	cases := []struct {
		name  string
		trust ClusterTrustBundleProjection
		// The label selector of the list, or "none" for no list.
		want string
	}{
		{"a signer with no selector", ClusterTrustBundleProjection{SignerName: &signer}, "none"},
		{"a selector with no signer", ClusterTrustBundleProjection{
			LabelSelector: &LabelSelector{MatchLabels: map[string]string{"a": "b"}}}, "none"},
		{"an empty selector", ClusterTrustBundleProjection{SignerName: &signer, LabelSelector: &LabelSelector{}}, ""},
		{"labels and expressions", ClusterTrustBundleProjection{SignerName: &signer, LabelSelector: &LabelSelector{
			MatchLabels: map[string]string{"mqtt.liken.sh/client-ca": "true"},
			MatchExpressions: []LabelSelectorRequirement{
				{Key: "rotation", Operator: "In", Values: []string{"next", "current"}},
				{Key: "retired", Operator: "DoesNotExist"},
				{Key: "zone", Operator: "NotIn", Values: []string{"b"}},
				{Key: "kept", Operator: "Exists"},
			}}}, "kept,mqtt.liken.sh/client-ca=true,!retired,rotation in (current,next),zone notin (b)"},
	}
	authority := newBrokerAuthority(t)
	for _, one := range cases {
		t.Run(one.name, func(t *testing.T) {
			var queries []url.Values
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				queries = append(queries, r.URL.Query())
				var list clusterTrustBundleList
				list.Items = append(list.Items, clusterTrustBundle{})
				list.Items[0].Spec.TrustBundle = string(authority.pem)
				_ = json.NewEncoder(w).Encode(list)
			}))
			t.Cleanup(server.Close)
			trust := one.trust
			trust.Path = "ca.crt"

			pool, err := readBrokerTrust(t.Context(), apiclient.New(server.URL, server.Client(), ""), &trust)

			if one.want == "none" {
				if len(queries) != 0 || pool != nil || err == nil || !strings.Contains(err.Error(), "selects no ClusterTrustBundle") {
					t.Errorf("listed %v and answered %v, %v, want no list and an error", queries, pool, err)
				}
				return
			}
			if err != nil || len(queries) != 1 {
				t.Fatalf("listed %v and answered %v, want one list", queries, err)
			}
			if got := queries[0].Get("fieldSelector"); got != "spec.signerName="+signer {
				t.Errorf("fieldSelector = %q, want the signer", got)
			}
			if got := queries[0].Get("labelSelector"); got != one.want {
				t.Errorf("labelSelector = %q, want %q", got, one.want)
			}
		})
	}
}
