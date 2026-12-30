package apiservertest

import (
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Refusal answers the list and the watch of one resource with 403, as the API
// server does for a program whose Role or ClusterRole doesn't have it.
type Refusal struct {
	resource string
	allowed  atomic.Bool
}

// Refuse returns a Refusal of resource, such as "pods", in every namespace.
func Refuse(resource string) *Refusal { return &Refusal{resource: resource} }

// Refuse puts a Refusal in front of the server's handler. It ends no open
// watch, so call it before the program starts.
func (s *Server) Refuse(resource string) *Refusal {
	s.mu.Lock()
	defer s.mu.Unlock()
	refusal := Refuse(resource)
	s.handler = refusal.Around(s.handler)
	return refusal
}

// Around returns next behind the Refusal.
func (r *Refusal) Around(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if !r.refuses(w, req) {
			next.ServeHTTP(w, req)
		}
	})
}

// Allow gives the permission. The program gets no message about it, as in a
// cluster.
func (r *Refusal) Allow() { r.allowed.Store(true) }

// refuses answers the request if it needs the permission.
func (r *Refusal) refuses(w http.ResponseWriter, req *http.Request) bool {
	parts := strings.Split(strings.Trim(req.URL.Path, "/"), "/")
	if r.allowed.Load() || req.Method != http.MethodGet || parts[len(parts)-1] != r.resource {
		return false
	}
	verb, group, name := "list", "", r.resource
	if req.URL.Query().Get("watch") == "true" {
		verb = "watch"
	}
	if parts[0] == "apis" {
		group = parts[1]
		name += "." + group
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusForbidden)
	_, _ = fmt.Fprintf(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","code":403,"message":%q}`,
		fmt.Sprintf("%s is forbidden: User \"system:serviceaccount:liken-system:operator\" cannot %s resource %q in API group %q at the cluster scope",
			name, verb, r.resource, group))
	return true
}

// Outlast keeps the refusal for an hour, gives the permission, and waits until
// goesOn reports that the program works with the kind. It fails the test when
// the hour leaves no line about the kind in the log, or more than three, and
// when the program takes longer than a minute to go on. It must run in a
// synctest bubble.
func (r *Refusal) Outlast(t testing.TB, log *Log, goesOn func() bool) {
	t.Helper()
	time.Sleep(time.Hour)
	lines := len(log.About(r.resource))
	if lines == 0 || lines > 3 {
		t.Errorf("an hour without the permission to read the %s logged %d lines about them, want 1 to 3", r.resource, lines)
	}
	if goesOn() {
		t.Errorf("the program works with the %s before it may read them, so this test shows nothing", r.resource)
	}
	r.Allow()
	allowed := time.Now()
	// The reflector's longest wait is a minute.
	for limit := time.Minute + 5*time.Second; !goesOn(); time.Sleep(time.Second) {
		if time.Since(allowed) > limit {
			t.Errorf("%s after the permission, the program doesn't work with the %s", limit, r.resource)
			return
		}
	}
	t.Logf("the hour logged %d lines, and the program works with the %s %s after the permission", lines, r.resource, time.Since(allowed))
}
