package podcertificates_test

// The fake API server of the signer's tests. It stores the objects that
// the signer reads and writes: the CA's Secret, the bundles, the
// requests, and the pods. The signer reads the requests and the bundles
// from the fake's maps, where an operator reads them from its watches.

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	authorizationv1 "k8s.io/api/authorization/v1"
	certificatesv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
)

// nthFault refuses the request when remaining reaches zero, and each
// request before it when every is set.
type nthFault struct {
	status, remaining int
	every             bool
}

type fakeAPI struct {
	mutex    sync.Mutex
	secrets  map[string]*corev1.Secret
	bundles  map[string]certificatesv1.ClusterTrustBundle
	requests map[string]*certificatesv1.PodCertificateRequest
	pods     map[string]*corev1.Pod
	// permitted are the users that a SubjectAccessReview allows.
	permitted map[string]bool
	// faults answers each request whose method and path start with a
	// key with that key's HTTP status.
	faults map[string]int
	// faultsAt answers only the nth request, from now, whose method and
	// path start with a key, with the HTTP status.
	faultsAt map[string]nthFault
	// listFailures answers each list and watch of a collection path
	// with an HTTP status.
	listFailures map[string]int
	// writes counts each write by its method and path.
	writes map[string]int
	uid    int
	// bundlesChanged runs after each bundle that the API server creates
	// or deletes, as the operator's watch of the bundles wakes the
	// signer.
	bundlesChanged func()
}

func newFakeAPI() *fakeAPI {
	return &fakeAPI{
		secrets:      map[string]*corev1.Secret{},
		bundles:      map[string]certificatesv1.ClusterTrustBundle{},
		requests:     map[string]*certificatesv1.PodCertificateRequest{},
		pods:         map[string]*corev1.Pod{},
		permitted:    map[string]bool{},
		faults:       map[string]int{},
		faultsAt:     map[string]nthFault{},
		listFailures: map[string]int{},
		writes:       map[string]int{},
	}
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if items, kind, collection := f.collection(r.URL.Path); collection && r.Method == http.MethodGet {
		f.serveCollection(w, r, items, kind)
		return
	}
	f.mutex.Lock()
	defer f.mutex.Unlock()
	body, _ := io.ReadAll(r.Body)
	route := r.Method + " " + r.URL.Path
	if r.Method != http.MethodGet {
		f.writes[route]++
	}
	for prefix, fault := range f.faultsAt {
		if !strings.HasPrefix(route, prefix) {
			continue
		}
		fault.remaining--
		f.faultsAt[prefix] = fault
		if fault.remaining == 0 {
			delete(f.faultsAt, prefix)
		}
		if fault.remaining == 0 || fault.every {
			http.Error(w, "the API server is unwell", fault.status)
			return
		}
	}
	for prefix, status := range f.faults {
		if strings.HasPrefix(route, prefix) {
			http.Error(w, "the API server is unwell", status)
			return
		}
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch {
	case strings.HasPrefix(r.URL.Path, "/api/v1/namespaces/") && parts[4] == "secrets":
		f.serveSecret(w, r, parts, body)
	case strings.HasPrefix(r.URL.Path, "/api/v1/namespaces/") && parts[4] == "pods":
		f.answer(w, f.pods[parts[3]+"/"+parts[5]])
	case strings.HasPrefix(r.URL.Path, "/apis/certificates.k8s.io/v1/namespaces/"):
		f.serveRequest(w, r, parts, body)
	case strings.HasPrefix(r.URL.Path, "/apis/certificates.k8s.io/v1/clustertrustbundles"):
		f.serveBundle(w, r, parts, body)
	case r.URL.Path == "/apis/authorization.k8s.io/v1/subjectaccessreviews":
		var review authorizationv1.SubjectAccessReview
		_ = json.Unmarshal(body, &review)
		review.Status.Allowed = f.permitted[review.Spec.User+" "+review.Spec.ResourceAttributes.Name]
		f.answer(w, &review)
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeAPI) serveSecret(w http.ResponseWriter, r *http.Request, parts []string, body []byte) {
	if r.Method == http.MethodGet {
		f.answer(w, f.secrets[parts[3]+"/"+parts[5]])
		return
	}
	var secret corev1.Secret
	_ = json.Unmarshal(body, &secret)
	key := secret.Namespace + "/" + secret.Name
	if r.Method == http.MethodPost && f.secrets[key] != nil {
		http.Error(w, "already exists", http.StatusConflict)
		return
	}
	if secret.UID == "" {
		f.uid++
		secret.UID = types.UID(fmt.Sprintf("secret-%d", f.uid))
	}
	f.secrets[key] = &secret
	f.answer(w, &secret)
}

func (f *fakeAPI) serveRequest(w http.ResponseWriter, r *http.Request, parts []string, body []byte) {
	key := parts[4] + "/" + parts[6]
	stored := f.requests[key]
	if r.Method == http.MethodGet {
		f.answer(w, stored)
		return
	}
	if stored == nil {
		http.NotFound(w, r)
		return
	}
	var written certificatesv1.PodCertificateRequest
	_ = json.Unmarshal(body, &written)
	// The API server allows one status write: a request with a final
	// condition refuses every later write.
	if len(stored.Status.Conditions) > 0 {
		http.Error(w, "the request already has its final condition", http.StatusUnprocessableEntity)
		return
	}
	stored.Status = written.Status
	f.answer(w, stored)
}

func (f *fakeAPI) serveBundle(w http.ResponseWriter, r *http.Request, parts []string, body []byte) {
	switch r.Method {
	case http.MethodPost:
		var bundle certificatesv1.ClusterTrustBundle
		_ = json.Unmarshal(body, &bundle)
		if _, found := f.bundles[bundle.Name]; found {
			http.Error(w, "already exists", http.StatusConflict)
			return
		}
		f.bundles[bundle.Name] = bundle
		f.answer(w, &bundle)
		f.notifyBundles()
	case http.MethodDelete:
		if _, found := f.bundles[parts[4]]; !found {
			http.NotFound(w, r)
			return
		}
		delete(f.bundles, parts[4])
		f.answer(w, map[string]string{"kind": "Status"})
		f.notifyBundles()
	}
}

func (f *fakeAPI) notifyBundles() {
	if f.bundlesChanged != nil {
		f.bundlesChanged()
	}
}

func answerJSON[T any](w http.ResponseWriter, object *T) {
	if object == nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(object)
}

func (f *fakeAPI) answer(w http.ResponseWriter, object any) {
	switch typed := object.(type) {
	case *corev1.Secret:
		answerJSON(w, typed)
	case *corev1.Pod:
		answerJSON(w, typed)
	case *certificatesv1.PodCertificateRequest:
		answerJSON(w, typed)
	default:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(object)
	}
}

// The reads of the signer's sources.

func (f *fakeAPI) requestList() []certificatesv1.PodCertificateRequest {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	var list []certificatesv1.PodCertificateRequest
	for _, key := range slices.Sorted(maps.Keys(f.requests)) {
		list = append(list, *f.requests[key].DeepCopy())
	}
	return list
}

func (f *fakeAPI) bundleList() []certificatesv1.ClusterTrustBundle {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	var list []certificatesv1.ClusterTrustBundle
	for _, key := range slices.Sorted(maps.Keys(f.bundles)) {
		list = append(list, f.bundles[key])
	}
	return list
}

// The test's own reads and writes.

func (f *fakeAPI) putPod(pod *corev1.Pod) {
	f.mutex.Lock()
	f.pods[pod.Namespace+"/"+pod.Name] = pod
	f.mutex.Unlock()
}

func (f *fakeAPI) putRequest(request *certificatesv1.PodCertificateRequest) {
	f.mutex.Lock()
	f.requests[request.Namespace+"/"+request.Name] = request
	f.mutex.Unlock()
}

func (f *fakeAPI) deleteRequest(request *certificatesv1.PodCertificateRequest) {
	f.mutex.Lock()
	delete(f.requests, request.Namespace+"/"+request.Name)
	f.mutex.Unlock()
}

func (f *fakeAPI) request(t *testing.T, request *certificatesv1.PodCertificateRequest) *certificatesv1.PodCertificateRequest {
	t.Helper()
	f.mutex.Lock()
	defer f.mutex.Unlock()
	stored := f.requests[request.Namespace+"/"+request.Name]
	if stored == nil {
		t.Fatalf("the request %s/%s does not exist", request.Namespace, request.Name)
	}
	return stored.DeepCopy()
}

func (f *fakeAPI) secret(namespace, name string) *corev1.Secret {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	if f.secrets[namespace+"/"+name] == nil {
		return nil
	}
	return f.secrets[namespace+"/"+name].DeepCopy()
}

func (f *fakeAPI) editSecret(namespace, name string, edit func(*corev1.Secret)) {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	if edit == nil {
		delete(f.secrets, namespace+"/"+name)
		return
	}
	edit(f.secrets[namespace+"/"+name])
}

func (f *fakeAPI) bundleNames() []string {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	return slices.Sorted(maps.Keys(f.bundles))
}

func (f *fakeAPI) fault(prefix string, status int) {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	if status == 0 {
		delete(f.faults, prefix)
		return
	}
	f.faults[prefix] = status
}

func (f *fakeAPI) count(route string) int {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	return f.writes[route]
}

func (f *fakeAPI) permit(user, signerName string) {
	f.mutex.Lock()
	f.permitted[user+" "+signerName] = true
	f.mutex.Unlock()
}

// collection answers the items of a collection that Signer.Watch lists
// and watches, the apiVersion and kind of its items as JSON fields, and
// whether the path is one.
func (f *fakeAPI) collection(path string) (func() []any, string, bool) {
	switch path {
	case "/apis/certificates.k8s.io/v1/podcertificaterequests":
		return func() []any { return asItems(f.requestList()) }, `"apiVersion":"certificates.k8s.io/v1","kind":"PodCertificateRequest"`, true
	case "/apis/certificates.k8s.io/v1/clustertrustbundles":
		return func() []any { return asItems(f.bundleList()) }, `"apiVersion":"certificates.k8s.io/v1","kind":"ClusterTrustBundle"`, true
	case "/api/v1/namespaces/" + namespace + "/secrets":
		return func() []any {
			if secret := f.secret(namespace, secretName); secret != nil {
				return []any{secret}
			}
			return nil
		}, `"apiVersion":"v1","kind":"Secret"`, true
	}
	return nil, "", false
}

func asItems[T any](list []T) []any {
	items := []any{}
	for index := range list {
		items = append(items, &list[index])
	}
	return items
}

// serveCollection answers a list, or a watch that stays open. A
// streaming list first sends each item and the bookmark that ends the
// initial events, as the API server does.
func (f *fakeAPI) serveCollection(w http.ResponseWriter, r *http.Request, items func() []any, kind string) {
	f.mutex.Lock()
	failure := f.listFailures[r.URL.Path]
	f.mutex.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if failure != 0 {
		w.WriteHeader(failure)
		_, _ = fmt.Fprintf(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":%q,"code":%d}`,
			strings.ReplaceAll(http.StatusText(failure), " ", ""), failure)
		return
	}
	query := r.URL.Query()
	if query.Get("watch") != "true" {
		_ = json.NewEncoder(w).Encode(map[string]any{"kind": "List", "apiVersion": "v1",
			"metadata": map[string]string{"resourceVersion": "1"}, "items": items()})
		return
	}
	if query.Get("sendInitialEvents") == "true" {
		for _, item := range items() {
			object, _ := json.Marshal(item)
			fmt.Fprintf(w, `{"type":"ADDED","object":%s}`+"\n", object)
		}
		fmt.Fprintf(w, `{"type":"BOOKMARK","object":{%s,"metadata":{"resourceVersion":"1","annotations":{"k8s.io/initial-events-end":"true"}}}}`+"\n", kind)
	}
	w.(http.Flusher).Flush()
	<-r.Context().Done()
}

func (f *fakeAPI) faultAt(prefix string, status, nth int) {
	f.mutex.Lock()
	f.faultsAt[prefix] = nthFault{status: status, remaining: nth}
	f.mutex.Unlock()
}

// faultFirst refuses the next n requests whose method and path start
// with prefix.
func (f *fakeAPI) faultFirst(prefix string, status, n int) {
	f.mutex.Lock()
	f.faultsAt[prefix] = nthFault{status: status, remaining: n, every: true}
	f.mutex.Unlock()
}

func (f *fakeAPI) failLists(path string, status int) {
	f.mutex.Lock()
	f.listFailures[path] = status
	f.mutex.Unlock()
}

func (f *fakeAPI) putBundle(bundle certificatesv1.ClusterTrustBundle) {
	f.mutex.Lock()
	f.bundles[bundle.Name] = bundle
	f.mutex.Unlock()
}
