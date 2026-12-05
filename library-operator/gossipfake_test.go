//go:build !pod

package main

// The fake API server of the gossip signer's tests. It has the objects
// that the signer reads and writes: the CA's Secret, the bundles, the
// requests, and the pods, and it records each Event. The signer reads
// the requests and the bundles from this fake's maps, where the process
// reads them from its watches.

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	certificatesv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

type gossipFake struct {
	mutex    sync.Mutex
	secret   *corev1.Secret
	bundles  map[string]certificatesv1.ClusterTrustBundle
	requests map[string]*certificatesv1.PodCertificateRequest
	pods     map[string]*Pod
	// statusFaults are the answers of the next status writes, in order:
	// an HTTP status and its message.
	statusFaults []gossipFault
	// writes records each write as method and path.
	writes []string
	events []gossipEvent
	// faults answers each request whose method and path start with a key
	// with that key's HTTP status.
	faults map[string]int
	// bundlesChanged runs after each create and delete of a bundle, as
	// the signer's watch of the bundles wakes it.
	bundlesChanged func()
	// podReads counts the GETs of each pod, by namespace and name.
	podReads map[string]int
}

// gossipEvent is one posted Event: its type, its reason, and the kind and
// name of its object.
type gossipEvent struct {
	Type, Reason, Object string
}

type gossipFault struct {
	status  int
	message string
}

func newGossipFake() *gossipFake {
	return &gossipFake{
		bundles:  map[string]certificatesv1.ClusterTrustBundle{},
		requests: map[string]*certificatesv1.PodCertificateRequest{},
		pods:     map[string]*Pod{},
		podReads: map[string]int{},
	}
}

func (f *gossipFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	body, _ := io.ReadAll(r.Body)
	if r.Method != http.MethodGet {
		f.writes = append(f.writes, r.Method+" "+r.URL.Path)
	}
	route := r.URL.Path
	for prefix, status := range f.faults {
		if strings.HasPrefix(r.Method+" "+route, prefix) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte("the API server is unwell"))
			return
		}
	}
	switch {
	case strings.HasSuffix(route, "/events"):
		var event events.Event
		_ = json.Unmarshal(body, &event)
		f.events = append(f.events, gossipEvent{event.Type, event.Reason, event.InvolvedObject.Kind + "/" + event.InvolvedObject.Name})
		event.Metadata.Name = "event"
		writeJSON(w, event)
	case strings.Contains(route, "/secrets"):
		f.serveSecret(w, r, body)
	case strings.HasPrefix(route, bundlesPath):
		f.serveBundle(w, r, body)
	case strings.Contains(route, "/podcertificaterequests/"):
		f.serveRequest(w, r, body)
	case route == "/api/v1/pods":
		f.listPods(w, r)
	case strings.Contains(route, "/pods/"):
		f.servePod(w, r, body)
	default:
		http.NotFound(w, r)
	}
}

func writeJSON(w http.ResponseWriter, object any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(object)
}

func (f *gossipFake) serveSecret(w http.ResponseWriter, r *http.Request, body []byte) {
	switch r.Method {
	case http.MethodGet:
		if f.secret == nil {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, f.secret)
	case http.MethodPost, http.MethodPut:
		secret := &corev1.Secret{}
		_ = json.Unmarshal(body, secret)
		if secret.UID == "" {
			secret.UID = "secret-uid"
		}
		f.secret = secret
		writeJSON(w, secret)
	}
}

func (f *gossipFake) serveBundle(w http.ResponseWriter, r *http.Request, body []byte) {
	switch r.Method {
	case http.MethodGet:
		// The signer lists its bundles by the field selector of its name.
		signer := strings.TrimPrefix(r.URL.Query().Get("fieldSelector"), "spec.signerName=")
		list := certificatesv1.ClusterTrustBundleList{}
		for _, name := range slices.Sorted(maps.Keys(f.bundles)) {
			if f.bundles[name].Spec.SignerName == signer {
				list.Items = append(list.Items, f.bundles[name])
			}
		}
		writeJSON(w, list)
	case http.MethodPost:
		bundle := certificatesv1.ClusterTrustBundle{}
		_ = json.Unmarshal(body, &bundle)
		if _, held := f.bundles[bundle.Name]; held {
			w.WriteHeader(http.StatusConflict)
			return
		}
		f.bundles[bundle.Name] = bundle
		writeJSON(w, bundle)
		f.wakeOnBundles()
	case http.MethodDelete:
		name, _ := url.PathUnescape(path.Base(r.URL.Path))
		delete(f.bundles, name)
		writeJSON(w, map[string]string{})
		f.wakeOnBundles()
	}
}

func (f *gossipFake) wakeOnBundles() {
	if f.bundlesChanged != nil {
		f.bundlesChanged()
	}
}

func (f *gossipFake) serveRequest(w http.ResponseWriter, r *http.Request, body []byte) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, certificatesPrefix+"/namespaces/"), "/")
	key := parts[0] + "/" + parts[2]
	held, found := f.requests[key]
	if !found {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodGet {
		writeJSON(w, held)
		return
	}
	if len(f.statusFaults) > 0 {
		fault := f.statusFaults[0]
		f.statusFaults = f.statusFaults[1:]
		w.WriteHeader(fault.status)
		_, _ = w.Write([]byte(fault.message))
		return
	}
	written := &certificatesv1.PodCertificateRequest{}
	_ = json.Unmarshal(body, written)
	held.Status = written.Status
	writeJSON(w, held)
}

func (f *gossipFake) listPods(w http.ResponseWriter, r *http.Request) {
	selector := r.URL.Query().Get("labelSelector")
	list := PodList{}
	for _, key := range slices.Sorted(maps.Keys(f.pods)) {
		pod := f.pods[key]
		if selectsLabels(selector, pod.Metadata.Labels) {
			list.Items = append(list.Items, *pod)
		}
	}
	writeJSON(w, list)
}

func (f *gossipFake) servePod(w http.ResponseWriter, r *http.Request, body []byte) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/namespaces/"), "/")
	key := parts[0] + "/" + parts[2]
	pod, found := f.pods[key]
	if !found {
		if r.Method == http.MethodGet {
			f.podReads[key]++
		}
		http.NotFound(w, r)
		return
	}
	switch r.Method {
	case http.MethodGet:
		f.podReads[key]++
		writeJSON(w, pod)
	case http.MethodPatch:
		patch := struct {
			Metadata struct {
				Annotations map[string]*string `json:"annotations"`
			} `json:"metadata"`
		}{}
		_ = json.Unmarshal(body, &patch)
		if pod.Metadata.Annotations == nil {
			pod.Metadata.Annotations = map[string]string{}
		}
		// A merge patch removes a key whose value is null.
		for k, v := range patch.Metadata.Annotations {
			if v == nil {
				delete(pod.Metadata.Annotations, k)
				continue
			}
			pod.Metadata.Annotations[k] = *v
		}
		writeJSON(w, pod)
	case http.MethodDelete:
		delete(f.pods, key)
		writeJSON(w, pod)
	}
}

// held reads under the lock.
func (f *gossipFake) request(namespace, name string) certificatesv1.PodCertificateRequest {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	return *f.requests[namespace+"/"+name]
}

func (f *gossipFake) heldPod(namespace, name string) *Pod {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	return f.pods[namespace+"/"+name]
}

func (f *gossipFake) bundleNames() []string {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	return slices.Sorted(maps.Keys(f.bundles))
}

func (f *gossipFake) countWrites(prefix string) int {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	count := 0
	for _, write := range f.writes {
		if strings.HasPrefix(write, prefix) {
			count++
		}
	}
	return count
}

func (f *gossipFake) postedEvents() []gossipEvent {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	return slices.Clone(f.events)
}

// The paths of the kinds the signer writes.
const (
	certificatesPrefix = "/apis/certificates.k8s.io/v1"
	bundlesPath        = certificatesPrefix + "/clustertrustbundles"
)

// signerFixture is the operator's signer running over the fake, in a
// synctest bubble. cache is the pods the watches have, which can differ
// from the pods the API server has.
type signerFixture struct {
	fake     *gossipFake
	operator *operator
	signer   *gossipSigner
	log      *lockedLog
}

// startSigner builds the signer over the fake, as the process builds it,
// and runs it until the test ends. The signer's first round runs before
// startSigner returns.
func startSigner(t *testing.T, fake *gossipFake, settings gossipSettings, cache map[string]*Pod) *signerFixture {
	t.Helper()
	f := stoppedSigner(t, fake, settings, cache)
	go f.signer.Run(t.Context())
	synctest.Wait()
	return f
}

// stoppedSigner builds the signer over the fake and does not run it.
func stoppedSigner(t *testing.T, fake *gossipFake, settings gossipSettings, cache map[string]*Pod) *signerFixture {
	t.Helper()
	server := apiservertest.Start(t, fake)
	client := apiclient.New(apiservertest.Host, server.Client(), "")
	o := &operator{
		client:    client,
		recorder:  events.New(t.Context(), client, eventComponent, events.Options{Instance: "library-operator-0", Log: io.Discard}),
		namespace: testOperatorNamespace,
		gossip:    settings,
		wake:      make(chan struct{}, 1),
		metrics:   newMetrics("test"),
	}
	log := &lockedLog{}
	sources := podcertificates.Sources{
		Requests: func() []certificatesv1.PodCertificateRequest {
			fake.mutex.Lock()
			defer fake.mutex.Unlock()
			var out []certificatesv1.PodCertificateRequest
			for _, key := range slices.Sorted(maps.Keys(fake.requests)) {
				out = append(out, *fake.requests[key])
			}
			return out
		},
		Bundles: func() []certificatesv1.ClusterTrustBundle {
			fake.mutex.Lock()
			defer fake.mutex.Unlock()
			var out []certificatesv1.ClusterTrustBundle
			for _, key := range slices.Sorted(maps.Keys(fake.bundles)) {
				out = append(out, fake.bundles[key])
			}
			return out
		},
		Synced:         func() bool { return true },
		RequestsSynced: func() bool { return true },
	}
	signer := o.newGossipSigner(sources, func(namespace, name string) (*Pod, bool) {
		pod, found := cache[namespace+"/"+name]
		return pod, found
	}, log)
	fake.mutex.Lock()
	fake.bundlesChanged = signer.Wake
	fake.mutex.Unlock()
	return &signerFixture{fake: fake, operator: o, signer: signer, log: log}
}

// settle wakes the signer, as a watch does on a change, and waits for
// its round.
func (f *signerFixture) settle() {
	f.signer.Wake()
	synctest.Wait()
}

// lockedLog is a log that the signer writes from its goroutine and a test
// reads.
type lockedLog struct {
	mutex sync.Mutex
	text  strings.Builder
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	return l.text.Write(p)
}

func (l *lockedLog) String() string {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	return l.text.String()
}

// The fake's state, read under its lock.
func (f *gossipFake) secretAnnotation(key string) (string, bool) {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	if f.secret == nil {
		return "", false
	}
	value, found := f.secret.Annotations[key]
	return value, found
}

// setSecretAnnotation sets an annotation on the CA's Secret, as a person
// does.
func (f *gossipFake) setSecretAnnotation(key, value string) {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	f.secret.Annotations[key] = value
}

// setFaults replaces the faults, under the lock.
func (f *gossipFake) setFaults(faults map[string]int) {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	f.faults = faults
}

// podReadsOf is how many times the signer read the pod from the API
// server.
func (f *gossipFake) podReadsOf(namespace, name string) int {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	return f.podReads[namespace+"/"+name]
}

// addPod puts a pod in the API server.
func (f *gossipFake) addPod(pod *Pod) {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	f.pods[pod.Metadata.Namespace+"/"+pod.Metadata.Name] = pod
}

// addRequest puts a request in the API server.
func (f *gossipFake) addRequest(request *certificatesv1.PodCertificateRequest) {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	f.requests[request.Namespace+"/"+request.Name] = request
}

// postedAbout is the Events of one object, named by kind and name.
func (f *gossipFake) postedAbout(object string) []gossipEvent {
	var out []gossipEvent
	for _, event := range f.postedEvents() {
		if event.Object == object {
			out = append(out, event)
		}
	}
	return out
}
