package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

// fakeAPI stores objects by path and serves the GET, POST, PUT, and
// DELETE requests that the agent sends. A POST stores the object at the
// collection path plus its metadata.name. It records every request that
// is not a GET, so a test can count writes.
type fakeAPI struct {
	mu      sync.Mutex
	objects map[string][]byte
	writes  []string
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Method != http.MethodGet {
		f.writes = append(f.writes, r.Method+" "+r.URL.Path)
	}
	switch r.Method {
	case http.MethodGet:
		body, ok := f.objects[r.URL.Path]
		if !ok {
			http.Error(w, `{"kind":"Status","code":404}`, http.StatusNotFound)
			return
		}
		_, _ = w.Write(body)
	case http.MethodPost, http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		path := r.URL.Path
		if r.Method == http.MethodPost {
			var named struct {
				Metadata struct{ Name string } `json:"metadata"`
			}
			_ = json.Unmarshal(body, &named)
			path += "/" + named.Metadata.Name
		}
		f.objects[path] = body
		_, _ = w.Write(body)
	case http.MethodDelete:
		delete(f.objects, r.URL.Path)
		_, _ = w.Write([]byte(`{}`))
	}
}

func (f *fakeAPI) put(t *testing.T, path string, object any) {
	t.Helper()
	body, err := json.Marshal(object)
	if err != nil {
		t.Fatalf("encoding the object at %s: %v", path, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objects[path] = body
}

func get[T any](t *testing.T, f *fakeAPI, path string) (T, bool) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	var out T
	body, ok := f.objects[path]
	if ok {
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("decoding the object at %s: %v", path, err)
		}
	}
	return out, ok
}

// writesTo counts the writes whose "METHOD path" starts with prefix.
func (f *fakeAPI) writesTo(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	count := 0
	for _, write := range f.writes {
		if strings.HasPrefix(write, prefix) {
			count++
		}
	}
	return count
}

func startAPI(t *testing.T) (*fakeAPI, *apiclient.Client) {
	t.Helper()
	api := &fakeAPI{objects: map[string][]byte{}}
	server := apiservertest.Start(t, api)
	return api, apiclient.New(apiservertest.Host, server.Client(), "")
}

// startAPIFailing starts an API server that fails every request with
// the status code.
func startAPIFailing(t *testing.T, code int) (*apiservertest.Server, *apiclient.Client) {
	t.Helper()
	server := apiservertest.Start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"kind":"Status","message":"etcdserver: request timed out"}`, code)
	}))
	return server, apiclient.New(apiservertest.Host, server.Client(), "")
}

func TestRejectedSliceWritesAreReported(t *testing.T) {
	for _, tc := range []struct {
		method  string
		current *ResourceSlice
		devices []SliceDevice
	}{
		{http.MethodPost, nil, []SliceDevice{{Name: "new"}}},
		{http.MethodPut, &ResourceSlice{}, []SliceDevice{{Name: "new"}}},
		{http.MethodDelete, &ResourceSlice{}, nil},
	} {
		t.Run(tc.method, func(t *testing.T) {
			api, _ := startAPI(t)
			if tc.current != nil {
				api.put(t, resourceSlicesPath+"/node-1-media.liken.sh", tc.current)
			}
			server := apiservertest.Start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == tc.method {
					http.Error(w, "not allowed", http.StatusForbidden)
					return
				}
				api.ServeHTTP(w, r)
			}))
			client := apiclient.New(apiservertest.Host, server.Client(), "")
			if err := ensureResourceSlice(client, "node-1", OwnerReference{}, tc.devices); err == nil {
				t.Errorf("ignored a refused %s", tc.method)
			}
		})
	}
}
