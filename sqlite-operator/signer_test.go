package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"testing"
	"testing/synctest"
	"time"

	cert "k8s.io/api/certificates/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/informer"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
)

func requestLeaf(t *testing.T, a *controlAPI, ns, name, account string, daemon bool) (cert.PodCertificateRequest, *ecdsa.PrivateKey) {
	t.Helper()
	pod := podcertificatestest.Pod(ns, name, account, "sqlite.liken.sh/peer")
	if daemon {
		pod.OwnerReferences = []meta.OwnerReference{{APIVersion: "apps/v1", Kind: "DaemonSet", Name: "sqlite-operator-node", UID: "child", Controller: new(true)}}
	}
	a.change("pods", pod)
	req := podcertificatestest.Request(pod, "sqlite.liken.sh/peer")
	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	check(t, err)
	req.Spec.StubPKCS10Request, err = x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	check(t, err)
	req.Spec.MaxExpirationSeconds = new(int32(7776000))
	a.change("podcertificaterequests", req)
	for _, o := range a.all("podcertificaterequests") {
		if o.GetName() == req.Name {
			result, err := informer.Convert[cert.PodCertificateRequest](o)
			check(t, err)
			equal(t, len(result.Status.Conditions), 1)
			return result, key
		}
	}
	t.Fatal("missing request")
	return *req, key
}

func issued(t *testing.T, a *controlAPI, ns, name, account string, daemon bool) tls.Certificate {
	t.Helper()
	req, key := requestLeaf(t, a, ns, name, account, daemon)
	equal(t, req.Status.Conditions[0].Type, "Issued")
	block, _ := pem.Decode([]byte(req.Status.CertificateChain))
	leaf, err := x509.ParseCertificate(block.Bytes)
	check(t, err)
	equal(t, leaf.NotAfter.Sub(leaf.NotBefore), 90*24*time.Hour)
	return tls.Certificate{Certificate: [][]byte{block.Bytes}, Leaf: leaf, PrivateKey: key}
}

func TestSignerDenials(t *testing.T) {
	for _, tc := range []struct {
		ns, account string
		daemon      bool
	}{
		{"test", "sqlite-operator-node", true}, {"system", "sqlite-operator-node", false}, {"test", "other", false},
	} {
		t.Run(tc.ns+"-"+tc.account, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a := startControl(t, example())
				req, _ := requestLeaf(t, a, tc.ns, "caller", tc.account, tc.daemon)
				equal(t, req.Status.Conditions[0].Type, "Denied")
				equal(t, req.Status.CertificateChain, "")
				equal(t, a.recorded.About("Pod", "caller")[0].Reason, "SQLiteCertificateDenied")
			})
		})
	}
}

func TestTheCertificateOfAnAgent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := startControl(t, example())
		agent := issued(t, a, "system", "agent", "sqlite-operator-node", true)
		equal(t, agent.Leaf.URIs[0].String(), "spiffe://sqlite.liken.sh/ns/system/sa/sqlite-operator-node")
		equal(t, agent.Leaf.DNSNames, []string{"node-1.sqlite-peer"})
		ca := only[cert.ClusterTrustBundle](t, a, "clustertrustbundles")
		authority, _ := pem.Decode([]byte(ca.Spec.TrustBundle))
		issuing, err := x509.ParseCertificate(authority.Bytes)
		check(t, err)
		// The CA backdates NotBefore by a minute for clock skew.
		equal(t, time.Until(issuing.NotAfter), 270*24*time.Hour)
		roots := x509.NewCertPool()
		equal(t, roots.AppendCertsFromPEM([]byte(ca.Spec.TrustBundle)), true)
		// An agent is the server of one link and the client of the other.
		for _, usage := range []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth} {
			_, err := agent.Leaf.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{usage}})
			check(t, err)
		}
	})
}

func TestReplacedDaemonSetCannotGetAPeerCertificate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := startControl(t, example())
		ds := availableAgents()
		ds.UID = "replacement"
		a.change("daemonsets", ds)
		req, _ := requestLeaf(t, a, "system", "former", "sqlite-operator-node", true)
		equal(t, req.Status.Conditions[0].Type, "Denied")
	})
}

func TestLifetimesComeFromTheEnvironment(t *testing.T) {
	read := func(value string) (time.Duration, error) {
		settings, err := signerSettings(func(name string) string { return map[string]string{"CERTIFICATE_LIFETIME": value}[name] })
		return settings.LeafLifetime, err
	}
	leaf, err := read("")
	check(t, err)
	equal(t, leaf, 90*24*time.Hour)
	leaf, err = read("1h")
	check(t, err)
	equal(t, leaf, time.Hour)
	_, err = read("soon")
	equal(t, err != nil, true)
}
