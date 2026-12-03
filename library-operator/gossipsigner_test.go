//go:build !pod

package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	certificatesv1 "k8s.io/api/certificates/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// memberPod is a pod with an agent of the store, on the node, with the
// member label and the certificate volume the pass gives it.
func memberPod(name string, store gossipStore, node string) *Pod {
	pod := &Pod{
		Metadata: ObjectMeta{Name: name, Namespace: testLibraryNamespace, UID: name + "-uid",
			Labels: map[string]string{gossipMemberLabel(store): memberLabelValue, scannerLabelKey: catalogLabelValue,
				gossipModeLabelKey: string(gossipMutualTLS)}},
		Spec: PodSpec{NodeName: node, Volumes: []Volume{
			gossipCertificateVolumeSource(store, defaultGossipSettings()),
		}},
	}
	return pod
}

// certificateRequest is the request the kubelet of node sends for the
// pod, with a fresh P-384 key.
func certificateRequest(t *testing.T, name string, pod *Pod, node string, annotations map[string]string) *certificatesv1.PodCertificateRequest {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	if err != nil {
		t.Fatal(err)
	}
	maximum := int32(86400 * 30)
	return &certificatesv1.PodCertificateRequest{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: testLibraryNamespace},
		Spec: certificatesv1.PodCertificateRequestSpec{
			SignerName: gossipSignerName, PodName: pod.Metadata.Name, PodUID: types.UID(pod.Metadata.UID),
			NodeName: types.NodeName(node), MaxExpirationSeconds: &maximum,
			StubPKCS10Request: csr, UnverifiedUserAnnotations: annotations,
		},
	}
}

func catalogAnnotations() map[string]string {
	return map[string]string{gossipStoreAnnotation: string(gossipCatalogStore)}
}

// conditionOf is the final condition the request carries, or empty.
func requestConditionOf(request certificatesv1.PodCertificateRequest) (string, string) {
	for _, condition := range request.Status.Conditions {
		return condition.Type, condition.Reason
	}
	return "", ""
}

// The fixture of one signing: the fake, one member pod in the watches
// and in the API server, and a CA.
func signingFixture(t *testing.T, cached bool) (*gossipFake, *gossipAuthority, *Pod) {
	t.Helper()
	fake := newGossipFake()
	pod := memberPod("house-catalog-0", gossipCatalogStore, "node-a")
	fake.pods[testLibraryNamespace+"/"+pod.Metadata.Name] = pod
	cache := map[string]*Pod{}
	if cached {
		cache[testLibraryNamespace+"/"+pod.Metadata.Name] = pod
	}
	return fake, testAuthority(t, fake, defaultGossipSettings(), cache), pod
}

func TestTheSignerIssuesAMemberItsStoreIdentityAndTheLeafAlone(t *testing.T) {
	for _, cached := range []bool{true, false} {
		t.Run(map[bool]string{true: "in the cache", false: "before the cache"}[cached], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake, authority, pod := signingFixture(t, cached)
				request := certificateRequest(t, "request-1", pod, "node-a", catalogAnnotations())
				fake.requests[testLibraryNamespace+"/request-1"] = request

				now := time.Now()
				authority.round(t.Context(), now)

				held := fake.request(testLibraryNamespace, "request-1")
				if kind, _ := requestConditionOf(held); kind != certificatesv1.PodCertificateRequestConditionTypeIssued {
					t.Fatalf("condition = %q, want Issued", kind)
				}
				block, rest := pem.Decode([]byte(held.Status.CertificateChain))
				if len(rest) != 0 {
					t.Errorf("the chain has %d bytes after the leaf, want the leaf alone", len(rest))
				}
				leaf, err := x509.ParseCertificate(block.Bytes)
				if err != nil {
					t.Fatal(err)
				}
				want := gossipIdentity(testLibraryNamespace, gossipCatalogStore)
				if len(leaf.URIs) != 1 || leaf.URIs[0].String() != want {
					t.Errorf("URIs = %v, want %s", leaf.URIs, want)
				}
				if got := leaf.NotAfter.Sub(leaf.NotBefore); got != 168*time.Hour {
					t.Errorf("lifetime = %s, want 168h", got)
				}
				if got := held.Status.BeginRefreshAt.Sub(leaf.NotBefore); got != 112*time.Hour {
					t.Errorf("refresh after %s, want two thirds of the lifetime", got)
				}
				if !leaf.NotBefore.Before(now) {
					t.Errorf("notBefore %s is not before now %s", leaf.NotBefore, now)
				}
				if err := leaf.CheckSignatureFrom(authority.ca.issuing.cert); err != nil {
					t.Errorf("the leaf does not verify against the CA: %v", err)
				}
			})
		})
	}
}

func TestTheLeafLifetimeIsTheLesserOfTheSettingAndTheRequest(t *testing.T) {
	tests := []struct {
		name    string
		maximum int32
		want    time.Duration
	}{
		{"the request allows more", 86400 * 30, 168 * time.Hour},
		{"the request allows less", 3600, time.Hour},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			maximum := test.maximum
			request := &certificatesv1.PodCertificateRequest{Spec: certificatesv1.PodCertificateRequestSpec{MaxExpirationSeconds: &maximum}}
			if got := leafLifetime(request, defaultGossipSettings()); got != test.want {
				t.Errorf("lifetime = %s, want %s", got, test.want)
			}
		})
	}
}

// A denial is final and the pod cannot ask again, so the signer records
// the refusal on the pod for the Catalog's condition, posts an Event, and
// leaves the pod for a person to delete once the cause is fixed.
func TestTheSignerRecordsADenialOnTheMemberAndKeepsIt(t *testing.T) {
	tests := []struct {
		name        string
		annotations map[string]string
		reason      string
		recorded    gossipStore
	}{
		{"a pod of another store", map[string]string{gossipStoreAnnotation: string(gossipProgressStore)}, denyPodNotMember, gossipProgressStore},
		{"no store", map[string]string{}, denyUnknownStore, ""},
		{"an unknown store", map[string]string{gossipStoreAnnotation: "other"}, denyUnknownStore, ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake, authority, pod := signingFixture(t, true)
				fake.requests[testLibraryNamespace+"/request-1"] = certificateRequest(t, "request-1", pod, "node-a", test.annotations)

				authority.round(t.Context(), time.Now())
				authority.round(t.Context(), time.Now())
				synctest.Wait()

				kind, reason := requestConditionOf(fake.request(testLibraryNamespace, "request-1"))
				if kind != certificatesv1.PodCertificateRequestConditionTypeDenied || reason != test.reason {
					t.Errorf("condition = %s %s, want Denied %s", kind, reason, test.reason)
				}
				held := fake.heldPod(testLibraryNamespace, pod.Metadata.Name)
				if held == nil || fake.countWrites("DELETE") != 0 {
					t.Fatal("the signer deleted the member pod")
				}
				for _, store := range []gossipStore{gossipCatalogStore, gossipProgressStore} {
					recorded := strings.HasPrefix(held.Metadata.Annotations[refusedAnnotation(store)], test.reason+" ")
					if recorded != (store == test.recorded) {
						t.Errorf("the %s refusal recorded = %v, want %v (%v)", store, recorded, store == test.recorded, held.Metadata.Annotations)
					}
				}
				events := fake.postedAbout("Pod/" + pod.Metadata.Name)
				if len(events) != 1 || events[0].Reason != reasonCertificateDenied {
					t.Errorf("Events = %+v, want one GossipCertificateDenied on the pod", events)
				}
			})
		})
	}
}

// A certificate issued later clears the store's record of a refusal.
func TestAnIssuedCertificateClearsTheRefusal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake, authority, pod := signingFixture(t, true)
		pod.Metadata.Annotations = map[string]string{refusedAnnotation(gossipCatalogStore): "SigningFailed 2026-01-01T00:00:00Z"}
		fake.requests[testLibraryNamespace+"/request-1"] = certificateRequest(t, "request-1", pod, "node-a", catalogAnnotations())

		authority.round(t.Context(), time.Now())

		held := fake.heldPod(testLibraryNamespace, pod.Metadata.Name)
		if _, found := held.Metadata.Annotations[refusedAnnotation(gossipCatalogStore)]; found {
			t.Errorf("annotations = %v, want the refusal cleared", held.Metadata.Annotations)
		}
	})
}

// The watches can hold an older pod than the API server: one not bound
// yet, or an earlier pod of the same name. A denial is final, so the
// signer decides a refusal on the pod the API server answers.
func TestTheSignerRefusesOnlyOnThePodTheAPIServerAnswers(t *testing.T) {
	tests := []struct {
		name   string
		cached func(*Pod)
		served func(*Pod)
		want   string
	}{
		{"cached copy unbound", func(pod *Pod) { pod.Spec.NodeName = "" }, nil, certificatesv1.PodCertificateRequestConditionTypeIssued},
		{"cached copy with an old UID of the same name", func(pod *Pod) { pod.Metadata.UID = "old" }, nil, certificatesv1.PodCertificateRequestConditionTypeIssued},
		{"a pod the API server answers unbound", func(pod *Pod) { pod.Spec.NodeName = "" }, func(pod *Pod) { pod.Spec.NodeName = "" }, ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake := newGossipFake()
				pod := memberPod("house-catalog-0", gossipCatalogStore, "node-a")
				cached := *pod
				cached.Spec.Volumes = slices.Clone(pod.Spec.Volumes)
				if test.cached != nil {
					test.cached(&cached)
				}
				if test.served != nil {
					test.served(pod)
				}
				fake.pods[testLibraryNamespace+"/"+pod.Metadata.Name] = pod
				authority := testAuthority(t, fake, defaultGossipSettings(),
					map[string]*Pod{testLibraryNamespace + "/" + pod.Metadata.Name: &cached})
				fake.requests[testLibraryNamespace+"/request-1"] = certificateRequest(t, "request-1", pod, "node-a", catalogAnnotations())

				authority.round(t.Context(), time.Now())

				if kind, reason := requestConditionOf(fake.request(testLibraryNamespace, "request-1")); kind != test.want {
					t.Errorf("condition = %q %s, want %q", kind, reason, test.want)
				}
			})
		})
	}
}

// The signer records refusals on, and the compromise procedure deletes,
// only pods this operator builds, which carry its name label.
func TestTheSignerLeavesAPodItDidNotBuild(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake, authority, pod := signingFixture(t, true)
		delete(pod.Metadata.Labels, scannerLabelKey)
		fake.requests[testLibraryNamespace+"/request-1"] = certificateRequest(t, "request-1", pod, "node-a",
			map[string]string{gossipStoreAnnotation: string(gossipProgressStore)})

		authority.round(t.Context(), time.Now())

		if got := fake.countWrites("PATCH"); got != 0 {
			t.Errorf("patches = %d, want none on a pod the operator did not build", got)
		}
	})
}

func TestTheSignerDeniesARequestForAPodThatIsGoneOrNotAMember(t *testing.T) {
	tests := []struct {
		name   string
		pod    func(*Pod)
		reason string
	}{
		{"no pod", nil, denyPodGone},
		{"not a member", func(pod *Pod) { pod.Metadata.Labels = nil }, denyPodNotMember},
		{"a member with no volume", func(pod *Pod) { pod.Spec.Volumes = nil }, denyPodNotMember},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake, authority, pod := signingFixture(t, false)
				request := certificateRequest(t, "request-1", pod, "node-a", catalogAnnotations())
				fake.requests[testLibraryNamespace+"/request-1"] = request
				if test.pod == nil {
					delete(fake.pods, testLibraryNamespace+"/"+pod.Metadata.Name)
				} else {
					test.pod(pod)
				}

				authority.round(t.Context(), time.Now())

				kind, reason := requestConditionOf(fake.request(testLibraryNamespace, "request-1"))
				if kind != certificatesv1.PodCertificateRequestConditionTypeDenied || reason != test.reason {
					t.Errorf("condition = %s %s, want Denied %s", kind, reason, test.reason)
				}
			})
		})
	}
}

func TestTheSignerTriesARefusedWriteAgain(t *testing.T) {
	tests := []struct {
		name  string
		fault gossipFault
	}{
		{"a conflict", gossipFault{http.StatusConflict, "the object has been modified"}},
		{"a notBefore in the future", gossipFault{http.StatusUnprocessableEntity, "status.notBefore: Invalid value: in the future"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake, authority, pod := signingFixture(t, true)
				fake.requests[testLibraryNamespace+"/request-1"] = certificateRequest(t, "request-1", pod, "node-a", catalogAnnotations())
				fake.statusFaults = []gossipFault{test.fault}

				now := time.Now()
				due := authority.round(t.Context(), now)
				if kind, _ := requestConditionOf(fake.request(testLibraryNamespace, "request-1")); kind != "" {
					t.Fatalf("condition after the refused write = %q, want none", kind)
				}
				if !due.After(now) || due.Sub(now) > time.Minute {
					t.Fatalf("the next try is at %s, want a short wait after %s", due, now)
				}
				authority.round(t.Context(), due)
				if kind, _ := requestConditionOf(fake.request(testLibraryNamespace, "request-1")); kind != certificatesv1.PodCertificateRequestConditionTypeIssued {
					t.Errorf("condition after the retry = %q, want Issued", kind)
				}
			})
		})
	}
}

func TestTheSignerWritesFailedAfterItsTriesOnARequestStillPending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake, authority, pod := signingFixture(t, true)
		fake.requests[testLibraryNamespace+"/request-1"] = certificateRequest(t, "request-1", pod, "node-a", catalogAnnotations())
		for range triesToFail {
			fake.statusFaults = append(fake.statusFaults, gossipFault{http.StatusInternalServerError, "the API server is unwell"})
		}

		at := time.Now()
		for range triesToFail {
			if next := authority.round(t.Context(), at); next.After(at) {
				at = next
			}
		}
		synctest.Wait()

		kind, reason := requestConditionOf(fake.request(testLibraryNamespace, "request-1"))
		if kind != certificatesv1.PodCertificateRequestConditionTypeFailed || reason != failSigningFailed {
			t.Errorf("condition = %s %s, want Failed %s", kind, reason, failSigningFailed)
		}
		held := fake.heldPod(testLibraryNamespace, pod.Metadata.Name)
		if held == nil || !strings.HasPrefix(held.Metadata.Annotations[refusedAnnotation(gossipCatalogStore)], failSigningFailed+" ") {
			t.Error("want the member pod kept, with the failure recorded")
		}
	})
}

func TestTheSignerWaitsForTheWatchesAndForTheRequestsToBeServed(t *testing.T) {
	tests := []struct {
		name   string
		ready  bool
		served bool
	}{
		{"the watches have not read", false, true},
		{"the cluster serves no requests", true, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake, authority, pod := signingFixture(t, true)
				fake.requests[testLibraryNamespace+"/request-1"] = certificateRequest(t, "request-1", pod, "node-a", catalogAnnotations())
				authority.ready = func() bool { return test.ready }
				authority.isServed.Store(test.served)

				authority.round(t.Context(), time.Now())

				if kind, _ := requestConditionOf(fake.request(testLibraryNamespace, "request-1")); kind != "" {
					t.Errorf("condition = %q, want the request left pending", kind)
				}
			})
		})
	}
}

// The signer records the notAfter on the pod, so an operator that starts
// again reads the fact from the pods and holds nothing in memory.
func TestAnIssuedCertificateNearItsEndIsAFactAfterARestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake, authority, pod := signingFixture(t, true)
		pod.Metadata.Labels[gossipModeLabelKey] = string(gossipMutualTLS)
		pod.Status.Phase = podRunning
		fake.requests[testLibraryNamespace+"/request-1"] = certificateRequest(t, "request-1", pod, "node-a", catalogAnnotations())
		now := time.Now()
		authority.round(t.Context(), now)

		catalog := housekeepingCatalog()
		catalog.Metadata.Namespace = testLibraryNamespace
		tests := []struct {
			name   string
			at     time.Time
			reason string
		}{
			{"a fresh certificate", now, gossipReasonMutualTLS},
			{"near its end", now.Add(150 * time.Hour), gossipReasonCertificatePending},
		}
		for _, test := range tests {
			restarted := &operator{gossip: defaultGossipSettings(), authority: fakeFacts{isServed: true}}
			members := []Pod{*fake.heldPod(testLibraryNamespace, pod.Metadata.Name)}
			restarted.planGossipModes(map[string][]*NamespaceCatalog{testLibraryNamespace: {catalog}}, members)
			condition, _, _ := restarted.gossipCondition(catalog, members, test.at)
			if condition.Reason != test.reason {
				t.Errorf("%s: reason = %s (%s), want %s", test.name, condition.Reason, condition.Message, test.reason)
			}
		}
	})
}

func TestTheSignerKeepsThePodOfAWrongNodeDenial(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake, authority, pod := signingFixture(t, true)
		fake.requests[testLibraryNamespace+"/request-1"] = certificateRequest(t, "request-1", pod, "node-b", catalogAnnotations())

		authority.round(t.Context(), time.Now())

		if _, reason := requestConditionOf(fake.request(testLibraryNamespace, "request-1")); reason != denyWrongNode {
			t.Errorf("reason = %s, want %s", reason, denyWrongNode)
		}
		if fake.heldPod(testLibraryNamespace, pod.Metadata.Name) == nil {
			t.Error("the pod of a WrongNode denial was deleted")
		}
	})
}

// A leaf never outlives the CA that signs it, because a peer rejects a
// chain whose CA has expired.
func TestALeafEndsNoLaterThanItsCA(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	ca, err := mintCA(caKeyECDSAP384, 10*time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	pod := memberPod("house-catalog-0", gossipCatalogStore, "node-a")
	leaf, err := signLeaf(certificateRequest(t, "request-1", pod, "node-a", catalogAnnotations()),
		gossipCatalogStore, ca, defaultGossipSettings(), now)
	if err != nil {
		t.Fatal(err)
	}
	if leaf.notAfter.After(ca.cert.NotAfter) || !leaf.beginRefreshAt.Before(leaf.notAfter) {
		t.Errorf("leaf ends %s and refreshes at %s, want no later than the CA's %s", leaf.notAfter, leaf.beginRefreshAt, ca.cert.NotAfter)
	}
}
