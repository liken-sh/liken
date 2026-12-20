//go:build !pod

package main

import (
	"context"
	"crypto/x509"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/election/electiontest"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
	"github.com/liken-sh/liken/kubernetes/podtls"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func apiPod(t *testing.T, api *coreAPI) (apiRuntime, *electiontest.Server) {
	t.Helper()
	t.Setenv(podNameVariable, "api-0")
	t.Setenv(podNamespaceVariable, "")
	t.Setenv(metricsAddressVariable, "")
	lease := electiontest.New(mediaSignerLease, defaultAPINamespace)
	certs := newCollectionServer()
	group := schema.GroupVersion{Group: "certificates.k8s.io", Version: "v1"}
	certs.serve(t, group.WithResource("clustertrustbundles"), "ClusterTrustBundle")
	certs.serve(t, group.WithResource("podcertificaterequests"), "PodCertificateRequest")
	mux := http.NewServeMux()
	mux.Handle("/api/", api.handler())
	mux.Handle("/apis/", certs.handler())
	client := testAPIClient(t, mux)
	return apiRuntime{client: client, signer: client, watcher: testWatcher(t, mux), lease: lease.Config(t)}, lease
}

func TestAPIReplicaLoadsTheExistingAuthorityAndReleasesItsLease(t *testing.T) {
	previous := serviceAccountDir
	serviceAccountDir = t.TempDir()
	t.Cleanup(func() { serviceAccountDir = previous })
	t.Setenv(apiPublicBaseVariable, "https://media.example")
	t.Setenv(apiMaxCompositionsVariable, "2")
	synctest.Test(t, func(t *testing.T) {
		api := newCoreAPI()
		ca := podcertificatestest.NewCA(t, podcertificates.ECDSAP384)
		seedCA(t, api, ca)
		pod, lease := apiPod(t, api)
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		server, err := pod.start(ctx)
		mustSucceed(t, err)
		synctest.Wait()
		mustMatch(t, lease.Holder() != "", true)
		mustMatch(t, server.publicBase, "https://media.example")
		mustMatch(t, cap(server.compositions), 2)
		mustSucceed(t, chainsTo(t, server.identity, ca, apiServiceNames(defaultAPINamespace)[0], x509.ExtKeyUsageServerAuth))
		cancel()
		synctest.Wait()
		mustMatch(t, lease.Holder(), "")
	})
}

func TestAPIRejectsBadSettingsBeforeAcquiringTheLease(t *testing.T) {
	for _, tc := range []struct{ key, value string }{
		{podtls.MinVersionVariable, "broken"}, {podcertificates.DefaultVariables.LeafLifetime, "not-a-duration"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)
			synctest.Test(t, func(t *testing.T) {
				pod, lease := apiPod(t, newCoreAPI())
				_, err := pod.start(t.Context())
				mustFail(t, err)
				mustMatch(t, strings.Contains(err.Error(), tc.key), true)
				mustMatch(t, lease.Holder(), "")
			})
		})
	}
}
