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

	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

// memberPod is a pod with an agent of the store, on the node, with the
// member label and the certificate volume the pass gives it.
func memberPod(name string, store gossipStore, node string) *Pod {
	pod := &Pod{
		Metadata: ObjectMeta{Name: name, Namespace: testLibraryNamespace, UID: name + "-uid",
			Labels: map[string]string{gossipMemberLabel(store): memberLabelValue, scannerLabelKey: catalogLabelValue}},
		Spec: PodSpec{NodeName: node, ServiceAccountName: clientAccountName, Volumes: []Volume{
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
			ServiceAccountName: clientAccountName,
			NodeName:           types.NodeName(node), MaxExpirationSeconds: &maximum,
			StubPKCS10Request: csr, UnverifiedUserAnnotations: annotations,
		},
	}
}

func catalogAnnotations() map[string]string {
	return map[string]string{gossipStoreAnnotation: string(gossipCatalogStore)}
}

// requestConditionOf is the final condition the request has, or empty.
func requestConditionOf(request certificatesv1.PodCertificateRequest) (string, string) {
	for _, condition := range request.Status.Conditions {
		return condition.Type, condition.Reason
	}
	return "", ""
}

// The fixture of one signing: the fake, one member pod in the watches
// and in the API server, and one request for it from node, which the
// running signer has answered.
func signOne(t *testing.T, cached bool, node string, annotations map[string]string, change func(*gossipFake, *Pod)) (*signerFixture, *Pod) {
	t.Helper()
	fake := newGossipFake()
	pod := memberPod("house-catalog-0", gossipCatalogStore, "node-a")
	fake.pods[testLibraryNamespace+"/"+pod.Metadata.Name] = pod
	fake.requests[testLibraryNamespace+"/request-1"] = certificateRequest(t, "request-1", pod, node, annotations)
	cache := map[string]*Pod{}
	if cached {
		cache[testLibraryNamespace+"/"+pod.Metadata.Name] = pod
	}
	if change != nil {
		change(fake, pod)
	}
	return startSigner(t, fake, defaultGossipSettings(), cache), pod
}

func TestTheSignerIssuesAMemberItsStoreIdentityAndTheLeafAlone(t *testing.T) {
	for _, cached := range []bool{true, false} {
		t.Run(map[bool]string{true: "in the cache", false: "before the cache"}[cached], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				now := time.Now()
				f, pod := signOne(t, cached, "node-a", catalogAnnotations(), nil)

				held := f.fake.request(testLibraryNamespace, "request-1")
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
				if len(leaf.URIs) != 1 || leaf.URIs[0].String() != want || leaf.Subject.CommonName != "" {
					t.Errorf("URIs = %v and common name %q, want %s and none", leaf.URIs, leaf.Subject.CommonName, want)
				}
				usages := []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}
				if !slices.Equal(leaf.ExtKeyUsage, usages) {
					t.Errorf("usages = %v, want client and server", leaf.ExtKeyUsage)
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
				authority, err := f.signer.Authority()
				if err != nil {
					t.Fatal(err)
				}
				if err := leaf.CheckSignatureFrom(authority.Issuing.Certificate); err != nil {
					t.Errorf("the leaf does not verify against the CA: %v", err)
				}
				// A pod in the cache is read from it, and only a pod that the
				// cache does not have is read from the API server.
				wantReads := map[bool]int{true: 0, false: 1}[cached]
				if got := f.fake.podReadsOf(testLibraryNamespace, pod.Metadata.Name); got != wantReads {
					t.Errorf("the signer read the pod from the API server %d times, want %d", got, wantReads)
				}
				annotations := f.fake.heldPod(testLibraryNamespace, pod.Metadata.Name).Metadata.Annotations
				if annotations[notAfterAnnotation(gossipCatalogStore)] != leaf.NotAfter.UTC().Format(time.RFC3339) {
					t.Errorf("annotations = %v, want the leaf's notAfter on the pod", annotations)
				}
			})
		})
	}
}

// A request that allows less than the setting gets the shorter leaf,
// and a leaf never outlives the CA that signs it, because a peer refuses
// a chain whose CA has expired.
func TestTheLeafLifetimeIsTheLeastOfTheSettingTheRequestAndTheCA(t *testing.T) {
	tests := []struct {
		name       string
		maximum    int32
		caLifetime time.Duration
		want       time.Duration
	}{
		{"the request allows more", 86400 * 30, 2160 * time.Hour, 168 * time.Hour},
		{"the request allows less", 3600, 2160 * time.Hour, time.Hour},
		{"the CA ends first", 86400 * 30, 10 * time.Hour, 10 * time.Hour},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake := newGossipFake()
				pod := memberPod("house-catalog-0", gossipCatalogStore, "node-a")
				fake.pods[testLibraryNamespace+"/"+pod.Metadata.Name] = pod
				request := certificateRequest(t, "request-1", pod, "node-a", catalogAnnotations())
				request.Spec.MaxExpirationSeconds = &test.maximum
				fake.requests[testLibraryNamespace+"/request-1"] = request
				settings := defaultGossipSettings()
				settings.caLifetime = test.caLifetime

				startSigner(t, fake, settings, nil)

				held := fake.request(testLibraryNamespace, "request-1")
				if held.Status.NotAfter == nil {
					t.Fatalf("status = %+v, want a leaf", held.Status)
				}
				// The CA starts a minute in the past, and so does the leaf.
				if got := held.Status.NotAfter.Sub(held.Status.NotBefore.Time); got < test.want || got > test.want+time.Minute {
					t.Errorf("lifetime = %s, want %s", got, test.want)
				}
			})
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
				f, pod := signOne(t, true, "node-a", test.annotations, nil)

				kind, reason := requestConditionOf(f.fake.request(testLibraryNamespace, "request-1"))
				if kind != certificatesv1.PodCertificateRequestConditionTypeDenied || reason != test.reason {
					t.Errorf("condition = %s %s, want Denied %s", kind, reason, test.reason)
				}
				held := f.fake.heldPod(testLibraryNamespace, pod.Metadata.Name)
				if held == nil || f.fake.countWrites("DELETE") != 0 {
					t.Fatal("the signer deleted the member pod")
				}
				for _, store := range []gossipStore{gossipCatalogStore, gossipProgressStore} {
					recorded := strings.HasPrefix(held.Metadata.Annotations[refusedAnnotation(store)], test.reason+" ")
					if recorded != (store == test.recorded) {
						t.Errorf("the %s refusal recorded = %v, want %v (%v)", store, recorded, store == test.recorded, held.Metadata.Annotations)
					}
				}
				events := f.fake.postedAbout("Pod/" + pod.Metadata.Name)
				if len(events) != 1 || events[0].Reason != "GossipCertificateDenied" {
					t.Errorf("Events = %+v, want one GossipCertificateDenied on the pod", events)
				}
			})
		})
	}
}

// A certificate issued later clears the store's record of a refusal.
func TestAnIssuedCertificateClearsTheRefusal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, pod := signOne(t, true, "node-a", catalogAnnotations(), func(_ *gossipFake, pod *Pod) {
			pod.Metadata.Annotations = map[string]string{refusedAnnotation(gossipCatalogStore): "SigningFailed 2026-01-01T00:00:00Z"}
		})

		held := f.fake.heldPod(testLibraryNamespace, pod.Metadata.Name)
		if _, found := held.Metadata.Annotations[refusedAnnotation(gossipCatalogStore)]; found {
			t.Errorf("annotations = %v, want the refusal cleared", held.Metadata.Annotations)
		}
	})
}

// The watches can have an older pod than the API server: one not bound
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
		{"cached copy that is not a member yet", func(pod *Pod) { pod.Metadata.Labels = nil }, nil, certificatesv1.PodCertificateRequestConditionTypeIssued},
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
				fake.requests[testLibraryNamespace+"/request-1"] = certificateRequest(t, "request-1", pod, "node-a", catalogAnnotations())

				startSigner(t, fake, defaultGossipSettings(), map[string]*Pod{testLibraryNamespace + "/" + pod.Metadata.Name: &cached})

				if kind, reason := requestConditionOf(fake.request(testLibraryNamespace, "request-1")); kind != test.want {
					t.Errorf("condition = %q %s, want %q", kind, reason, test.want)
				}
			})
		})
	}
}

// The signer records refusals on, and the compromise procedure deletes,
// only pods this operator builds, which have its name label.
func TestTheSignerLeavesAPodItDidNotBuild(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, _ := signOne(t, true, "node-a", map[string]string{gossipStoreAnnotation: string(gossipProgressStore)},
			func(_ *gossipFake, pod *Pod) { delete(pod.Metadata.Labels, scannerLabelKey) })

		if got := f.fake.countWrites("PATCH"); got != 0 {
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
		{"no pod", nil, podcertificates.DenyPodGone},
		{"not a member", func(pod *Pod) { pod.Metadata.Labels = nil }, denyPodNotMember},
		{"a member with a volume of the other store", func(pod *Pod) {
			pod.Spec.Volumes = []Volume{gossipCertificateVolumeSource(gossipProgressStore, defaultGossipSettings())}
		}, denyPodNotMember},
		{"a member with no volume", func(pod *Pod) { pod.Spec.Volumes = nil }, podcertificates.DenyNoProjection},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f, _ := signOne(t, false, "node-a", catalogAnnotations(), func(fake *gossipFake, pod *Pod) {
					if test.pod == nil {
						delete(fake.pods, testLibraryNamespace+"/"+pod.Metadata.Name)
						return
					}
					test.pod(pod)
				})

				kind, reason := requestConditionOf(f.fake.request(testLibraryNamespace, "request-1"))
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
				f, _ := signOne(t, true, "node-a", catalogAnnotations(), func(fake *gossipFake, _ *Pod) {
					fake.statusFaults = []gossipFault{test.fault}
				})
				if kind, _ := requestConditionOf(f.fake.request(testLibraryNamespace, "request-1")); kind != "" {
					t.Fatalf("condition after the refused write = %q, want none", kind)
				}

				time.Sleep(podcertificates.FirstRetry)
				synctest.Wait()

				if kind, _ := requestConditionOf(f.fake.request(testLibraryNamespace, "request-1")); kind != certificatesv1.PodCertificateRequestConditionTypeIssued {
					t.Errorf("condition after the retry = %q, want Issued", kind)
				}
			})
		})
	}
}

// unwellStatus makes the fake refuse the next writes of a request's
// status.
func unwellStatus(writes int) func(*gossipFake, *Pod) {
	return func(fake *gossipFake, _ *Pod) {
		for range writes {
			fake.statusFaults = append(fake.statusFaults, gossipFault{http.StatusInternalServerError, "the API server is unwell"})
		}
	}
}

// After its last try the signer writes Failed and records it on the
// member.
func TestTheSignerWritesFailedAfterItsTriesOnARequestStillPending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, pod := signOne(t, true, "node-a", catalogAnnotations(), unwellStatus(podcertificates.TriesToFail))

		time.Sleep(10 * time.Minute)
		synctest.Wait()

		kind, reason := requestConditionOf(f.fake.request(testLibraryNamespace, "request-1"))
		if kind != certificatesv1.PodCertificateRequestConditionTypeFailed || reason != podcertificates.FailSigningFailed {
			t.Errorf("condition = %s %s, want Failed %s", kind, reason, podcertificates.FailSigningFailed)
		}
		held := f.fake.heldPod(testLibraryNamespace, pod.Metadata.Name)
		if held == nil || !strings.HasPrefix(held.Metadata.Annotations[refusedAnnotation(gossipCatalogStore)], podcertificates.FailSigningFailed+" ") {
			t.Error("want the member pod kept, with the failure recorded")
		}
	})
}

// A refused write of Failed waits like any other try. Each try after the
// last waits the longest retry, so ten minutes have room for a few
// writes, and not for one write for each refusal of the API server.
func TestARefusedWriteOfFailedWaitsForTheNextTry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, _ := signOne(t, true, "node-a", catalogAnnotations(), unwellStatus(40))

		time.Sleep(10 * time.Minute)
		synctest.Wait()

		if writes := f.fake.countWrites("PUT " + certificatesPrefix); writes > 20 {
			t.Errorf("the signer wrote the request's status %d times in ten minutes, want a wait between tries", writes)
		}
		if kind, _ := requestConditionOf(f.fake.request(testLibraryNamespace, "request-1")); kind != "" {
			t.Errorf("condition = %q, want the request pending while the API server refuses each write", kind)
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
				fake := newGossipFake()
				pod := memberPod("house-catalog-0", gossipCatalogStore, "node-a")
				fake.pods[testLibraryNamespace+"/"+pod.Metadata.Name] = pod
				fake.requests[testLibraryNamespace+"/request-1"] = certificateRequest(t, "request-1", pod, "node-a", catalogAnnotations())
				f := stoppedSigner(t, fake, defaultGossipSettings(), nil)
				sources := podcertificates.Sources{
					Requests: func() []certificatesv1.PodCertificateRequest {
						return []certificatesv1.PodCertificateRequest{fake.request(testLibraryNamespace, "request-1")}
					},
					Bundles:        func() []certificatesv1.ClusterTrustBundle { return nil },
					Synced:         func() bool { return test.ready },
					RequestsSynced: func() bool { return test.served },
				}
				signer := f.operator.newGossipSigner(sources, func(string, string) (*Pod, bool) { return nil, false }, f.log)

				go signer.Run(t.Context())
				synctest.Wait()

				if kind, _ := requestConditionOf(fake.request(testLibraryNamespace, "request-1")); kind != "" {
					t.Errorf("condition = %q, want the request left pending", kind)
				}
			})
		})
	}
}

// The signer records the notAfter on the pod, so an operator that starts
// again reads the fact from the pods and has nothing in memory.
func TestAnIssuedCertificateNearItsEndIsAFactAfterARestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		f, pod := signOne(t, true, "node-a", catalogAnnotations(), func(_ *gossipFake, pod *Pod) { pod.Status.Phase = podRunning })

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
			members := []Pod{*f.fake.heldPod(testLibraryNamespace, pod.Metadata.Name)}
			condition, _ := restarted.gossipCondition(catalog, members, test.at)
			if condition.Reason != test.reason {
				t.Errorf("%s: reason = %s (%s), want %s", test.name, condition.Reason, condition.Message, test.reason)
			}
		}
	})
}

// A request for a pod that a new pod of the same name replaced is
// denied as PodGone. The new pod's own request can still be issued, so
// the denial is not recorded on it, and GossipSecured does not name it.
func TestADenialForAReplacedPodIsNotRecordedOnItsReplacement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, pod := signOne(t, false, "node-a", catalogAnnotations(), func(fake *gossipFake, pod *Pod) {
			replacement := *pod
			replacement.Metadata.UID = "new-uid"
			fake.pods[testLibraryNamespace+"/"+pod.Metadata.Name] = &replacement
		})

		if _, reason := requestConditionOf(f.fake.request(testLibraryNamespace, "request-1")); reason != podcertificates.DenyPodGone {
			t.Errorf("reason = %s, want %s", reason, podcertificates.DenyPodGone)
		}
		held := f.fake.heldPod(testLibraryNamespace, pod.Metadata.Name)
		if len(held.Metadata.Annotations) != 0 || f.fake.countWrites("PATCH") != 0 {
			t.Errorf("annotations = %v, want no record on the replacement", held.Metadata.Annotations)
		}
	})
}

// Another node sent a WrongNode request, and the pod's own certificate
// is not affected, so the pod stays and records nothing. The signer logs
// the denial and posts no Event, because another node's kubelet could
// otherwise put a warning on any pod.
func TestTheSignerKeepsThePodOfAWrongNodeDenial(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, pod := signOne(t, true, "node-b", catalogAnnotations(), nil)

		if _, reason := requestConditionOf(f.fake.request(testLibraryNamespace, "request-1")); reason != podcertificates.DenyWrongNode {
			t.Errorf("reason = %s, want %s", reason, podcertificates.DenyWrongNode)
		}
		held := f.fake.heldPod(testLibraryNamespace, pod.Metadata.Name)
		if held == nil || len(held.Metadata.Annotations) != 0 {
			t.Errorf("the pod of a WrongNode denial is %+v, want it kept with no record", held)
		}
		if events := f.fake.postedAbout("Pod/" + pod.Metadata.Name); len(events) != 0 {
			t.Errorf("Events = %+v, want none", events)
		}
		if !strings.Contains(f.log.String(), "denied the certificate request") {
			t.Errorf("log = %q, want a line about the denial", f.log.String())
		}
	})
}
