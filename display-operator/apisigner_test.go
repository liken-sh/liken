package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/events/eventstest"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
)

func TestTheSignerChoosesTheLeafOfEachPod(t *testing.T) {
	permitted := func() (bool, error) { return true, nil }
	cases := []struct {
		name           string
		namespace      string
		serviceAccount string
		mayUse         func() (bool, error)
		dnsNames       []string
		uri            string
		reason         string
		failed         bool
	}{
		{
			name: "the capture pod of a node", namespace: sidecarNamespace, serviceAccount: captureServiceAccount,
			dnsNames: []string{"node-1.display-capture"},
			uri:      "spiffe://display.liken.sh/ns/liken-system/sa/display-capture",
		},
		{
			name: "a permitted pod", namespace: "kiosk", serviceAccount: "viewer", mayUse: permitted,
			uri: "spiffe://display.liken.sh/ns/kiosk/sa/viewer",
		},
		{
			name: "display-capture's name in another namespace", namespace: "kiosk", serviceAccount: captureServiceAccount,
			mayUse: permitted, uri: "spiffe://display.liken.sh/ns/kiosk/sa/display-capture",
		},
		{
			name: "display-api itself", namespace: sidecarNamespace, serviceAccount: apiServiceName,
			reason: reasonSignedInMemory,
		},
		{
			name: "a pod with no binding", namespace: "kiosk", serviceAccount: "viewer",
			mayUse: func() (bool, error) { return false, nil }, reason: reasonNotPermitted,
		},
		{
			name: "a review that failed", namespace: "kiosk", serviceAccount: "viewer",
			mayUse: func() (bool, error) { return false, errors.New("the API server is restarting") }, failed: true,
		},
	}
	for _, row := range cases {
		t.Run(row.name, func(t *testing.T) {
			leaf, reason, refusal, err := chooseLeaf(sidecarNamespace, row.namespace, "node-1", row.serviceAccount, row.mayUse)

			if (err != nil) != row.failed || reason != row.reason {
				t.Fatalf("chooseLeaf answered the error %v and the refusal %s %q", err, reason, refusal)
			}
			if row.failed || row.reason != "" {
				return
			}
			if leaf.URI != row.uri || !slices.Equal(leaf.DNSNames, row.dnsNames) {
				t.Errorf("the leaf names %s and %v, want %s and %v", leaf.URI, leaf.DNSNames, row.uri, row.dnsNames)
			}
		})
	}
}

// objects is a fake API server for the objects that display-api reads,
// writes, and deletes at its start and after a compromise. It records
// each request as "METHOD path".
type objects struct {
	mu       sync.Mutex
	held     map[string]any
	requests []string
}

func (o *objects) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.requests = append(o.requests, r.Method+" "+r.URL.Path)
	w.Header().Set("Content-Type", "application/json")
	object, held := o.held[r.URL.Path]
	switch {
	case r.Method == http.MethodGet && held:
		_ = json.NewEncoder(w).Encode(object)
	case r.Method == http.MethodDelete && held:
		delete(o.held, r.URL.Path)
		fmt.Fprint(w, `{}`)
	case r.Method == http.MethodPost || r.Method == http.MethodPut:
		var written ConfigMap
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &written)
		path := r.URL.Path
		if r.Method == http.MethodPost {
			path += "/" + written.Metadata.Name
		}
		o.held[path] = written
		_, _ = w.Write(body)
	default:
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"kind":"Status","code":404}`)
	}
}

func (o *objects) sent() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.requests)
}

func objectsClient(t *testing.T, o *objects) *apiclient.Client {
	return apiclient.New(apiservertest.Host, apiservertest.Start(t, o).Client(), "")
}

// The leader deletes the Secrets that an earlier release minted, also
// when a pod of that release writes one again during a rolling update,
// and leaves a display-api-tls that the owner brought, which has no
// ca.key.
func TestTheLeaderDeletesTheSecretsThatAnEarlierReleaseMinted(t *testing.T) {
	cases := []struct {
		name    string
		apiData map[string][]byte
		kept    bool
	}{
		{"minted by the API", map[string][]byte{caKeyKey: []byte("key")}, false},
		{"brought by the owner", map[string][]byte{"tls.crt": []byte("leaf")}, true},
	}
	for _, row := range cases {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				store := newSecretStore(t, sidecarNamespace)
				store.put(Secret{Metadata: objectMeta{Name: oldAPISecret, Namespace: sidecarNamespace}, Data: row.apiData})
				store.put(Secret{Metadata: objectMeta{Name: oldCaptureSecret, Namespace: sidecarNamespace}})

				removeOldSecrets(t.Context(), store.watcher(), store.client(), sidecarNamespace)
				synctest.Wait()
				store.put(Secret{Metadata: objectMeta{Name: oldCaptureSecret, Namespace: sidecarNamespace}})
				synctest.Wait()

				names := store.names()
				if slices.Contains(names, oldCaptureSecret) {
					t.Errorf("the Secret %s survived its second write", oldCaptureSecret)
				}
				if slices.Contains(names, oldAPISecret) != row.kept {
					t.Errorf("the Secret %s is kept: %t, want %t", oldAPISecret, !row.kept, row.kept)
				}
			})
		})
	}
}

// For one release, the ConfigMap display-api-ca has the CAs of the
// bundles, and the API writes it only when they change.
func TestTheTrustAnchorFollowsTheCAs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first, second := podcertificatestest.NewCA(t, podcertificates.MLDSA87), podcertificatestest.NewCA(t, podcertificates.ECDSAP384)
		o := &objects{held: map[string]any{}}
		anchor := &trustAnchor{client: objectsClient(t, o), namespace: sidecarNamespace}
		path := configMapsPath(sidecarNamespace) + "/" + trustAnchorMap

		anchor.publish(t.Context(), first.Trusted)
		anchor.publish(t.Context(), first.Trusted)
		both := append(slices.Clone(first.Trusted), second.Trusted...)
		anchor.publish(t.Context(), both)

		written := o.held[path].(ConfigMap).Data[caCertKey]
		if got := parseCertificates([]byte(written)); len(got) != 2 || !got[1].Equal(second.Issuing.Certificate) {
			t.Errorf("the ConfigMap has %d CAs, want the first and the second", len(got))
		}
		writes := 0
		for _, request := range o.sent() {
			if !strings.HasPrefix(request, http.MethodGet) {
				writes++
			}
		}
		if writes != 2 {
			t.Errorf("the anchor wrote %d times, want 2, once for each change", writes)
		}
	})
}

// After a compromise, the API deletes each capture pod that was created
// before it, and posts a warning for the client pods that it did not
// build.
func TestACompromiseDeletesTheCapturePodsCreatedBeforeIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := time.Now()
		pods := &corev1.PodList{Items: []corev1.Pod{
			{ObjectMeta: metav1.ObjectMeta{Name: "display-capture-old", CreationTimestamp: metav1.NewTime(started.Add(-time.Hour))}},
			{ObjectMeta: metav1.ObjectMeta{Name: "display-capture-new", CreationTimestamp: metav1.NewTime(started.Add(time.Second))}},
		}}
		podsPath := "/api/v1/namespaces/" + sidecarNamespace + "/pods"
		o := &objects{held: map[string]any{podsPath: pods, podsPath + "/display-capture-old": pods.Items[0]}}
		recorded := &eventstest.Events{}
		server := apiservertest.Start(t, recorded.Around(o))
		client := apiclient.New(apiservertest.Host, server.Client(), "")
		recorder := events.New(t.Context(), client, apiComponent, events.Options{Log: io.Discard})
		secret := events.ObjectReference{APIVersion: "v1", Kind: "Secret", Namespace: sidecarNamespace, Name: caSecretName}

		sentence, err := restartAfterCompromise(t.Context(), client, recorder, sidecarNamespace, secret, started)
		synctest.Wait()

		if err != nil {
			t.Fatalf("the compromise procedure: %v", err)
		}
		if !slices.Contains(o.sent(), http.MethodDelete+" "+podsPath+"/display-capture-old") ||
			slices.Contains(o.sent(), http.MethodDelete+" "+podsPath+"/display-capture-new") {
			t.Errorf("the API sent %v, want a delete of the old pod alone", o.sent())
		}
		if !strings.Contains(sentence, "Deleted 1") {
			t.Errorf("the sentence is %q, want it to count 1 pod", sentence)
		}
		reasons := []string{}
		for _, event := range recorded.List() {
			reasons = append(reasons, event.Reason)
		}
		if !slices.Contains(reasons, reasonCACompromiseRestartPods) {
			t.Errorf("the API posted %v, want %s", reasons, reasonCACompromiseRestartPods)
		}
	})
}

// The API signs its leaf again two thirds of the way through its life,
// at a handshake, and at once when another CA signs.
func TestTheAPISignsItsLeafAgainWhenItIsDueOrTheCAChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first, second := podcertificatestest.NewCA(t, podcertificates.MLDSA87), podcertificatestest.NewCA(t, podcertificates.MLDSA87)
		current := first
		identity := &apiIdentity{
			namespace: sidecarNamespace,
			lifetime:  podcertificates.DefaultSettings().LeafLifetime,
			read: func(_ context.Context) (*podcertificates.Authority, error) {
				return current.Authority, nil
			},
			now: time.Now,
		}
		if identity.ready() {
			t.Fatal("the API is ready before it read the CA")
		}
		if err := identity.load(t.Context()); err != nil {
			t.Fatalf("loading the first CA: %v", err)
		}
		served := servedLeaf(t, identity)

		time.Sleep(identity.lifetime / 2)
		if !servedLeaf(t, identity).Equal(served) {
			t.Error("the API signed a new leaf halfway through the old one's life")
		}
		time.Sleep(identity.lifetime / 4)
		renewed := servedLeaf(t, identity)
		if renewed.Equal(served) {
			t.Error("the API serves the same leaf three quarters through its life")
		}

		current = second
		if err := identity.load(t.Context()); err != nil {
			t.Fatalf("loading the second CA: %v", err)
		}
		if err := servedLeaf(t, identity).CheckSignatureFrom(second.Issuing.Certificate); err != nil {
			t.Errorf("the leaf after the CA changed is not from the new CA: %v", err)
		}
	})
}

func servedLeaf(t *testing.T, identity *apiIdentity) *x509.Certificate {
	t.Helper()
	leaf, err := identity.certificate()
	if err != nil {
		t.Fatalf("the API's leaf: %v", err)
	}
	return leaf.Leaf
}

// fakeLease is a campaign that takes the Lease at once. lose ends the
// term as client-go does when a renewal fails.
type fakeLease struct {
	lost        func()
	steppedDown bool
}

func (f *fakeLease) Run()                            {}
func (f *fakeLease) Await(stop context.Context) bool { return stop.Err() == nil }
func (f *fakeLease) MayWrite() error                 { return nil }
func (f *fakeLease) StepDown()                       { f.steppedDown = true }

// A replica that loses the Lease stops signing and campaigns again,
// and the process does not exit. When the API stops, the leader steps
// down.
func TestALostLeaseEndsTheTermAndTheReplicaCampaignsAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithCancel(t.Context())
		var campaigns []*fakeLease
		terms := 0
		elect := func(lost func()) (leaseHolder, error) {
			campaigns = append(campaigns, &fakeLease{lost: lost})
			return campaigns[len(campaigns)-1], nil
		}
		ended := make(chan error)
		go func() {
			ended <- campaign(ctx, elect, func(term context.Context, _ leaseHolder) bool {
				terms++
				<-term.Done()
				return true
			})
		}()
		synctest.Wait()

		campaigns[0].lost()
		synctest.Wait()
		if terms != 2 || len(campaigns) != 2 {
			t.Fatalf("after a lost Lease the replica led %d terms in %d campaigns, want 2 in 2", terms, len(campaigns))
		}
		stop()

		if err := <-ended; err != nil {
			t.Fatalf("the campaign: %v", err)
		}
		if campaigns[0].steppedDown || !campaigns[1].steppedDown {
			t.Errorf("stepped down: the lost term %t, the last term %t, want false and true",
				campaigns[0].steppedDown, campaigns[1].steppedDown)
		}
	})
}

// The leader writes the ConfigMap display-api-ca again when someone
// deletes it or edits it.
func TestTheTrustAnchorIsWrittenAgainAfterADeleteOrAnEdit(t *testing.T) {
	cases := []struct {
		name   string
		change func(store *objectStore)
	}{
		{"deleted", func(store *objectStore) { store.remove(trustAnchorMap) }},
		{"edited", func(store *objectStore) {
			store.put(ConfigMap{Metadata: objectMeta{Name: trustAnchorMap, Namespace: sidecarNamespace},
				Data: map[string]string{caCertKey: "an edit"}})
		}},
	}
	for _, row := range cases {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ca := podcertificatestest.NewCA(t, podcertificates.MLDSA87)
				store := newConfigMapStore(t, sidecarNamespace)
				anchor := &trustAnchor{client: store.client(), namespace: sidecarNamespace}
				go anchor.follow(t.Context(), store.watcher())
				anchor.publish(t.Context(), ca.Trusted)
				synctest.Wait()

				row.change(store)
				synctest.Wait()

				want := string(podcertificates.EncodeCertificates(ca.Trusted...))
				if got, _ := store.configMapData(trustAnchorMap)[caCertKey].(string); got != want {
					t.Errorf("the ConfigMap has %q, want the CAs again", got)
				}
			})
		})
	}
}
