package main

// The eviction subresource of a pod, decided from the budgets that a
// test seeds. The API server decides an eviction from the status that
// the disruption controller writes into each PodDisruptionBudget, and
// no controller runs in a test. So the test writes that status itself,
// and decideEviction reads it the way the API server's eviction REST does
// (pkg/registry/core/pod/storage/eviction.go in kubernetes/kubernetes:
// canIgnorePDB, the unhealthy pod eviction policy, and checkAndDecrement).

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
)

// evictionBudget is the part of a PodDisruptionBudget that the API server reads
// when it decides an eviction. Generation and ObservedGeneration stand
// for metadata.generation and status.observedGeneration, and the counts
// are the fields of the same names in the budget's status.
type evictionBudget struct {
	Namespace, Name string
	MatchLabels     map[string]string
	// UnhealthyPodEvictionPolicy is IfHealthyBudget or AlwaysAllow. An
	// empty policy is IfHealthyBudget, as the API server defaults it.
	UnhealthyPodEvictionPolicy     string
	Generation, ObservedGeneration int64
	CurrentHealthy, DesiredHealthy int32
	DisruptionsAllowed             int32
}

// evictionPod is the part of a pod that an eviction reads. Phase is the
// pod's status.phase, Ready its Ready condition, and Deleting whether it
// has a deletionTimestamp.
type evictionPod struct {
	Labels   map[string]string
	Phase    string
	Ready    bool
	Deleting bool
}

// fakeEvictions serves POST /api/v1/namespaces/{namespace}/pods/{name}/eviction
// from a test's own store of pods and budgets. Pod reads one pod, and
// false answers 404. Budgets reads the budgets of a namespace. Evicted
// is called for each admitted eviction, so the store deletes the pod as
// the API server does.
type fakeEvictions struct {
	Pod     func(namespace, name string) (evictionPod, bool)
	Budgets func(namespace string) []*evictionBudget
	Evicted func(namespace, name string)

	// The API server charges a budget in one write that fails on a
	// conflict, so two evictions never spend one allowance. The lock
	// gives the same result.
	mu sync.Mutex
}

func (e *fakeEvictions) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeEvictionStatus(w, http.StatusMethodNotAllowed, "MethodNotAllowed", "the eviction subresource accepts only POST")
		return
	}
	// The path is /api/v1/namespaces/{namespace}/pods/{name}/eviction.
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	namespace, name := parts[len(parts)-4], parts[len(parts)-2]
	var eviction struct{}
	if err := json.NewDecoder(r.Body).Decode(&eviction); err != nil {
		writeEvictionStatus(w, http.StatusBadRequest, "BadRequest", "the Eviction does not decode: "+err.Error())
		return
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	pod, ok := e.Pod(namespace, name)
	if !ok {
		writeEvictionStatus(w, http.StatusNotFound, "NotFound", `pods "`+name+`" not found`)
		return
	}
	switch code := decideEviction(pod, e.Budgets(namespace)); code {
	case http.StatusCreated:
		e.Evicted(namespace, name)
		writeEvictionStatus(w, code, "", "")
	case http.StatusTooManyRequests:
		writeEvictionStatus(w, code, "TooManyRequests", "Cannot evict pod as it would violate the pod's disruption budget.")
	default:
		writeEvictionStatus(w, code, "InternalError", "This pod has more than one PodDisruptionBudget, which the eviction subresource does not support.")
	}
}

// decideEviction decides one eviction as the API server does, and returns the
// HTTP status of the answer: 201 admitted, 429 refused, and 500 for a
// pod that two budgets select. An eviction of a ready pod lowers
// DisruptionsAllowed of the budget that admits it, as the API server's
// write of the budget's status does.
func decideEviction(pod evictionPod, budgets []*evictionBudget) int {
	// A pod that is deleting, has not started, or has ended takes
	// nothing from the workload's availability, so the API server
	// deletes it without a look at the budgets.
	if pod.Deleting || pod.Phase == "Pending" || pod.Phase == "Succeeded" || pod.Phase == "Failed" {
		return http.StatusCreated
	}
	var selecting []*evictionBudget
	for _, budget := range budgets {
		if budgetSelects(budget.MatchLabels, pod.Labels) {
			selecting = append(selecting, budget)
		}
	}
	switch len(selecting) {
	case 0:
		return http.StatusCreated
	case 1:
	default:
		return http.StatusInternalServerError
	}
	budget := selecting[0]
	// A pod that is not ready adds nothing to currentHealthy. The API
	// server takes it without a charge when the policy is AlwaysAllow, or
	// when the budget is healthy and desires a healthy pod at all, and it
	// reads no generation for that. Otherwise the pod is charged like a
	// ready one.
	if !pod.Ready {
		if budget.UnhealthyPodEvictionPolicy == "AlwaysAllow" {
			return http.StatusCreated
		}
		if budget.CurrentHealthy >= budget.DesiredHealthy && budget.DesiredHealthy > 0 {
			return http.StatusCreated
		}
	}
	// Until the disruption controller has observed the budget's newest
	// spec, its allowance describes an older spec, and the API server
	// refuses to charge it.
	if budget.ObservedGeneration < budget.Generation {
		return http.StatusTooManyRequests
	}
	if budget.DisruptionsAllowed > 0 {
		budget.DisruptionsAllowed--
		return http.StatusCreated
	}
	return http.StatusTooManyRequests
}

// budgetSelects reports whether every pair of a matchLabels selector is on
// the pod. An empty selector budgetSelects every pod, as in policy/v1.
func budgetSelects(matchLabels, labels map[string]string) bool {
	for key, value := range matchLabels {
		if labels[key] != value {
			return false
		}
	}
	return true
}

// writeEvictionStatus answers with a metav1.Status, the body that client-go
// decodes into an error whose reason a caller can test, such as
// apierrors.IsTooManyRequests.
func writeEvictionStatus(w http.ResponseWriter, code int, reason, message string) {
	status := map[string]any{"kind": "Status", "apiVersion": "v1", "code": code}
	if code == http.StatusCreated {
		status["status"] = "Success"
	} else {
		status["status"], status["reason"], status["message"] = "Failure", reason, message
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(status)
}
