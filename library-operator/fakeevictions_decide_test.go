package main

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

var evictionLabels = map[string]string{"store": "catalog"}

// observedEvictionBudget builds a budget that the disruption controller has
// observed, over the pods labelled evictionLabels.
func observedEvictionBudget(currentHealthy, desiredHealthy, allowed int32) *evictionBudget {
	return &evictionBudget{
		Namespace:          "media",
		Name:               "catalog",
		MatchLabels:        evictionLabels,
		Generation:         1,
		ObservedGeneration: 1,
		CurrentHealthy:     currentHealthy,
		DesiredHealthy:     desiredHealthy,
		DisruptionsAllowed: allowed,
	}
}

func readyEvictionPod() evictionPod {
	return evictionPod{Labels: evictionLabels, Phase: "Running", Ready: true}
}

func notReadyEvictionPod() evictionPod {
	return evictionPod{Labels: evictionLabels, Phase: "Running"}
}

func withEvictionPolicy(budget *evictionBudget, policy string) *evictionBudget {
	budget.UnhealthyPodEvictionPolicy = policy
	return budget
}

func unobservedBudget(budget *evictionBudget) *evictionBudget {
	budget.Generation = 2
	return budget
}

// Each case is one rule of the API server's eviction REST, and the
// allowance that the budget has after the eviction shows whether the
// eviction charged it.
func TestEvictDecidesAsTheAPIServerDoes(t *testing.T) {
	cases := []struct {
		name        string
		pod         evictionPod
		budgets     []*evictionBudget
		want        int
		wantAllowed int32
	}{
		{"a ready pod with an allowance is charged", readyEvictionPod(), []*evictionBudget{observedEvictionBudget(3, 2, 1)}, http.StatusCreated, 0},
		{"a ready pod with no allowance is refused", readyEvictionPod(), []*evictionBudget{observedEvictionBudget(2, 2, 0)}, http.StatusTooManyRequests, 0},
		{"an unobservedBudget budget refuses", readyEvictionPod(), []*evictionBudget{unobservedBudget(observedEvictionBudget(3, 2, 1))}, http.StatusTooManyRequests, 1},
		{"a not-ready pod under a healthy budget is not charged", notReadyEvictionPod(), []*evictionBudget{observedEvictionBudget(2, 2, 0)}, http.StatusCreated, 0},
		{"a not-ready pod under an unhealthy budget is refused", notReadyEvictionPod(), []*evictionBudget{observedEvictionBudget(1, 2, 0)}, http.StatusTooManyRequests, 0},
		{"a not-ready pod under an unhealthy budget with an allowance is charged", notReadyEvictionPod(), []*evictionBudget{observedEvictionBudget(1, 2, 1)}, http.StatusCreated, 0},
		{"a not-ready pod under a budget that desires none is charged", notReadyEvictionPod(), []*evictionBudget{observedEvictionBudget(0, 0, 1)}, http.StatusCreated, 0},
		{"a not-ready pod under a budget that desires none and allows none is refused", notReadyEvictionPod(), []*evictionBudget{observedEvictionBudget(0, 0, 0)}, http.StatusTooManyRequests, 0},
		{"a not-ready pod under a healthy unobservedBudget budget is admitted", notReadyEvictionPod(), []*evictionBudget{unobservedBudget(observedEvictionBudget(2, 2, 0))}, http.StatusCreated, 0},
		{"a not-ready pod under an unhealthy unobservedBudget budget is refused", notReadyEvictionPod(), []*evictionBudget{unobservedBudget(observedEvictionBudget(1, 2, 1))}, http.StatusTooManyRequests, 1},
		{"IfHealthyBudget named is the default", notReadyEvictionPod(), []*evictionBudget{withEvictionPolicy(observedEvictionBudget(1, 2, 0), "IfHealthyBudget")}, http.StatusTooManyRequests, 0},
		{"AlwaysAllow admits a not-ready pod", notReadyEvictionPod(), []*evictionBudget{withEvictionPolicy(observedEvictionBudget(1, 2, 0), "AlwaysAllow")}, http.StatusCreated, 0},
		{"a pending pod skips the budget", evictionPod{Labels: evictionLabels, Phase: "Pending"}, []*evictionBudget{observedEvictionBudget(1, 2, 0)}, http.StatusCreated, 0},
		{"a succeeded pod skips the budget", evictionPod{Labels: evictionLabels, Phase: "Succeeded"}, []*evictionBudget{observedEvictionBudget(1, 2, 0)}, http.StatusCreated, 0},
		{"a failed pod skips the budget", evictionPod{Labels: evictionLabels, Phase: "Failed"}, []*evictionBudget{observedEvictionBudget(1, 2, 0)}, http.StatusCreated, 0},
		{"a deleting pod skips the budget", evictionPod{Labels: evictionLabels, Phase: "Running", Ready: true, Deleting: true}, []*evictionBudget{observedEvictionBudget(2, 2, 0)}, http.StatusCreated, 0},
		{"a pod no budget budgetSelects is admitted", evictionPod{Labels: map[string]string{"store": "progress"}, Phase: "Running", Ready: true}, []*evictionBudget{observedEvictionBudget(2, 2, 0)}, http.StatusCreated, 0},
		{"a pod two budgets select fails", readyEvictionPod(), []*evictionBudget{observedEvictionBudget(3, 2, 1), observedEvictionBudget(3, 2, 1)}, http.StatusInternalServerError, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := decideEviction(c.pod, c.budgets)

			if got != c.want {
				t.Errorf("the eviction answers %d, want %d", got, c.want)
			}
			if allowed := c.budgets[0].DisruptionsAllowed; allowed != c.wantAllowed {
				t.Errorf("the budget allows %d disruptions after, want %d", allowed, c.wantAllowed)
			}
		})
	}
}

// evictionStore is the pods and the budget of one namespace that a test's
// fakeEvictions reads, and the pods that it evicted.
type evictionStore struct {
	mu      sync.Mutex
	pods    map[string]evictionPod
	budgets []*evictionBudget
	evicted []string
}

func (s *evictionStore) evictions() *fakeEvictions {
	return &fakeEvictions{
		Pod: func(_, name string) (evictionPod, bool) {
			s.mu.Lock()
			defer s.mu.Unlock()
			pod, ok := s.pods[name]
			return pod, ok
		},
		Budgets: func(string) []*evictionBudget { return s.budgets },
		Evicted: func(namespace, name string) {
			s.mu.Lock()
			defer s.mu.Unlock()
			delete(s.pods, name)
			s.evicted = append(s.evicted, namespace+"/"+name)
		},
	}
}

type evictionStatus struct {
	Kind   string `json:"kind"`
	Status string `json:"status"`
	Reason string `json:"reason"`
	Code   int    `json:"code"`
}

func postEviction(t *testing.T, client *http.Client, method, pod, body string) (int, evictionStatus) {
	t.Helper()
	url := apiservertest.Host + "/api/v1/namespaces/media/pods/" + pod + "/eviction"
	req, err := http.NewRequestWithContext(t.Context(), method, url, strings.NewReader(body))
	if err != nil {
		t.Fatalf("building the request: %v", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("sending the eviction: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	var answer evictionStatus
	_ = json.NewDecoder(resp.Body).Decode(&answer)
	return resp.StatusCode, answer
}

const evictionRequestBody = `{"apiVersion":"policy/v1","kind":"Eviction","metadata":{"name":"catalog-2","namespace":"media"}}`

// Each answer carries a Status body in the shape client-go decodes, so
// a client reads the reason of a refusal as it does from the API server.
func TestEvictionsAnswersWithAStatus(t *testing.T) {
	cases := []struct {
		name       string
		method     string
		pod        string
		body       string
		allowed    int32
		want       int
		wantStatus evictionStatus
		wantGone   []string
	}{
		{"an admitted eviction deletes the pod", http.MethodPost, "catalog-2", evictionRequestBody, 1, http.StatusCreated, evictionStatus{Kind: "Status", Status: "Success", Code: http.StatusCreated}, []string{"media/catalog-2"}},
		{"a refused eviction keeps the pod", http.MethodPost, "catalog-2", evictionRequestBody, 0, http.StatusTooManyRequests, evictionStatus{Kind: "Status", Status: "Failure", Reason: "TooManyRequests", Code: http.StatusTooManyRequests}, nil},
		{"a pod that does not exist", http.MethodPost, "catalog-9", evictionRequestBody, 1, http.StatusNotFound, evictionStatus{Kind: "Status", Status: "Failure", Reason: "NotFound", Code: http.StatusNotFound}, nil},
		{"a body that does not decode", http.MethodPost, "catalog-2", "{", 1, http.StatusBadRequest, evictionStatus{Kind: "Status", Status: "Failure", Reason: "BadRequest", Code: http.StatusBadRequest}, nil},
		{"a method other than POST", http.MethodGet, "catalog-2", "", 1, http.StatusMethodNotAllowed, evictionStatus{Kind: "Status", Status: "Failure", Reason: "MethodNotAllowed", Code: http.StatusMethodNotAllowed}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				store := &evictionStore{
					pods:    map[string]evictionPod{"catalog-2": readyEvictionPod()},
					budgets: []*evictionBudget{observedEvictionBudget(3, 2, c.allowed)},
				}
				client := apiservertest.Start(t, store.evictions()).Client()

				got, answer := postEviction(t, client, c.method, c.pod, c.body)

				if got != c.want || answer != c.wantStatus {
					t.Errorf("the eviction answers %d %+v, want %d %+v", got, answer, c.want, c.wantStatus)
				}
				if strings.Join(store.evicted, ",") != strings.Join(c.wantGone, ",") {
					t.Errorf("evicted %v, want %v", store.evicted, c.wantGone)
				}
			})
		})
	}
}

// Two evictions sent at once against a budget that allows one each read
// the allowance that the other left, so exactly one is admitted.
func TestConcurrentEvictionsChargeTheBudgetOnceEach(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &evictionStore{
			pods:    map[string]evictionPod{"catalog-1": readyEvictionPod(), "catalog-2": readyEvictionPod()},
			budgets: []*evictionBudget{observedEvictionBudget(3, 2, 1)},
		}
		client := apiservertest.Start(t, store.evictions()).Client()

		codes := make(chan int, 2)
		var sent sync.WaitGroup
		for _, pod := range []string{"catalog-1", "catalog-2"} {
			sent.Go(func() {
				code, _ := postEviction(t, client, http.MethodPost, pod, evictionRequestBody)
				codes <- code
			})
		}
		sent.Wait()
		got := []int{<-codes, <-codes}
		slices.Sort(got)

		if !slices.Equal(got, []int{http.StatusCreated, http.StatusTooManyRequests}) || len(store.evicted) != 1 {
			t.Errorf("the evictions answer %v and evicted %v, want one admitted and one refused", got, store.evicted)
		}
	})
}
