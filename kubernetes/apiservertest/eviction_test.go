package apiservertest_test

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

var copyLabels = map[string]string{"store": "catalog"}

// observedBudget builds a budget that the disruption controller has
// observed, over the pods labelled copyLabels.
func observedBudget(currentHealthy, desiredHealthy, allowed int32) *apiservertest.Budget {
	return &apiservertest.Budget{
		Namespace:          "media",
		Name:               "catalog",
		MatchLabels:        copyLabels,
		Generation:         1,
		ObservedGeneration: 1,
		CurrentHealthy:     currentHealthy,
		DesiredHealthy:     desiredHealthy,
		DisruptionsAllowed: allowed,
	}
}

func readyCopy() apiservertest.EvictedPod {
	return apiservertest.EvictedPod{Labels: copyLabels, Phase: "Running", Ready: true}
}

func notReadyCopy() apiservertest.EvictedPod {
	return apiservertest.EvictedPod{Labels: copyLabels, Phase: "Running"}
}

func withPolicy(budget *apiservertest.Budget, policy string) *apiservertest.Budget {
	budget.UnhealthyPodEvictionPolicy = policy
	return budget
}

func unobserved(budget *apiservertest.Budget) *apiservertest.Budget {
	budget.Generation = 2
	return budget
}

// Each case is one rule of the API server's eviction REST, and the
// allowance that the budget has after the eviction shows whether the
// eviction charged it.
func TestEvictDecidesAsTheAPIServerDoes(t *testing.T) {
	cases := []struct {
		name        string
		pod         apiservertest.EvictedPod
		budgets     []*apiservertest.Budget
		want        int
		wantAllowed int32
	}{
		{"a ready pod with an allowance is charged", readyCopy(), []*apiservertest.Budget{observedBudget(3, 2, 1)}, http.StatusCreated, 0},
		{"a ready pod with no allowance is refused", readyCopy(), []*apiservertest.Budget{observedBudget(2, 2, 0)}, http.StatusTooManyRequests, 0},
		{"an unobserved budget refuses", readyCopy(), []*apiservertest.Budget{unobserved(observedBudget(3, 2, 1))}, http.StatusTooManyRequests, 1},
		{"a not-ready pod under a healthy budget is not charged", notReadyCopy(), []*apiservertest.Budget{observedBudget(2, 2, 0)}, http.StatusCreated, 0},
		{"a not-ready pod under an unhealthy budget is refused", notReadyCopy(), []*apiservertest.Budget{observedBudget(1, 2, 0)}, http.StatusTooManyRequests, 0},
		{"a not-ready pod under an unhealthy budget with an allowance is charged", notReadyCopy(), []*apiservertest.Budget{observedBudget(1, 2, 1)}, http.StatusCreated, 0},
		{"a not-ready pod under a budget that desires none is charged", notReadyCopy(), []*apiservertest.Budget{observedBudget(0, 0, 1)}, http.StatusCreated, 0},
		{"a not-ready pod under a budget that desires none and allows none is refused", notReadyCopy(), []*apiservertest.Budget{observedBudget(0, 0, 0)}, http.StatusTooManyRequests, 0},
		{"a not-ready pod under a healthy unobserved budget is admitted", notReadyCopy(), []*apiservertest.Budget{unobserved(observedBudget(2, 2, 0))}, http.StatusCreated, 0},
		{"a not-ready pod under an unhealthy unobserved budget is refused", notReadyCopy(), []*apiservertest.Budget{unobserved(observedBudget(1, 2, 1))}, http.StatusTooManyRequests, 1},
		{"IfHealthyBudget named is the default", notReadyCopy(), []*apiservertest.Budget{withPolicy(observedBudget(1, 2, 0), "IfHealthyBudget")}, http.StatusTooManyRequests, 0},
		{"AlwaysAllow admits a not-ready pod", notReadyCopy(), []*apiservertest.Budget{withPolicy(observedBudget(1, 2, 0), "AlwaysAllow")}, http.StatusCreated, 0},
		{"a pending pod skips the budget", apiservertest.EvictedPod{Labels: copyLabels, Phase: "Pending"}, []*apiservertest.Budget{observedBudget(1, 2, 0)}, http.StatusCreated, 0},
		{"a succeeded pod skips the budget", apiservertest.EvictedPod{Labels: copyLabels, Phase: "Succeeded"}, []*apiservertest.Budget{observedBudget(1, 2, 0)}, http.StatusCreated, 0},
		{"a failed pod skips the budget", apiservertest.EvictedPod{Labels: copyLabels, Phase: "Failed"}, []*apiservertest.Budget{observedBudget(1, 2, 0)}, http.StatusCreated, 0},
		{"a deleting pod skips the budget", apiservertest.EvictedPod{Labels: copyLabels, Phase: "Running", Ready: true, Deleting: true}, []*apiservertest.Budget{observedBudget(2, 2, 0)}, http.StatusCreated, 0},
		{"a pod no budget selects is admitted", apiservertest.EvictedPod{Labels: map[string]string{"store": "progress"}, Phase: "Running", Ready: true}, []*apiservertest.Budget{observedBudget(2, 2, 0)}, http.StatusCreated, 0},
		{"a pod two budgets select fails", readyCopy(), []*apiservertest.Budget{observedBudget(3, 2, 1), observedBudget(3, 2, 1)}, http.StatusInternalServerError, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := apiservertest.Evict(c.pod, c.budgets)

			if got != c.want {
				t.Errorf("the eviction answers %d, want %d", got, c.want)
			}
			if allowed := c.budgets[0].DisruptionsAllowed; allowed != c.wantAllowed {
				t.Errorf("the budget allows %d disruptions after, want %d", allowed, c.wantAllowed)
			}
		})
	}
}

// fakeStore is the pods and the budget of one namespace that a test's
// Evictions reads, and the pods that it evicted.
type fakeStore struct {
	mu      sync.Mutex
	pods    map[string]apiservertest.EvictedPod
	budgets []*apiservertest.Budget
	evicted []string
}

func (s *fakeStore) evictions() *apiservertest.Evictions {
	return &apiservertest.Evictions{
		Pod: func(_, name string) (apiservertest.EvictedPod, bool) {
			s.mu.Lock()
			defer s.mu.Unlock()
			pod, ok := s.pods[name]
			return pod, ok
		},
		Budgets: func(string) []*apiservertest.Budget { return s.budgets },
		Evicted: func(namespace, name string) {
			s.mu.Lock()
			defer s.mu.Unlock()
			delete(s.pods, name)
			s.evicted = append(s.evicted, namespace+"/"+name)
		},
	}
}

type status struct {
	Kind   string `json:"kind"`
	Status string `json:"status"`
	Reason string `json:"reason"`
	Code   int    `json:"code"`
}

func evict(t *testing.T, client *http.Client, method, pod, body string) (int, status) {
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
	var answer status
	_ = json.NewDecoder(resp.Body).Decode(&answer)
	return resp.StatusCode, answer
}

const evictionBody = `{"apiVersion":"policy/v1","kind":"Eviction","metadata":{"name":"catalog-2","namespace":"media"}}`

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
		wantStatus status
		wantGone   []string
	}{
		{"an admitted eviction deletes the pod", http.MethodPost, "catalog-2", evictionBody, 1, http.StatusCreated, status{Kind: "Status", Status: "Success", Code: http.StatusCreated}, []string{"media/catalog-2"}},
		{"a refused eviction keeps the pod", http.MethodPost, "catalog-2", evictionBody, 0, http.StatusTooManyRequests, status{Kind: "Status", Status: "Failure", Reason: "TooManyRequests", Code: http.StatusTooManyRequests}, nil},
		{"a pod that does not exist", http.MethodPost, "catalog-9", evictionBody, 1, http.StatusNotFound, status{Kind: "Status", Status: "Failure", Reason: "NotFound", Code: http.StatusNotFound}, nil},
		{"a body that does not decode", http.MethodPost, "catalog-2", "{", 1, http.StatusBadRequest, status{Kind: "Status", Status: "Failure", Reason: "BadRequest", Code: http.StatusBadRequest}, nil},
		{"a method other than POST", http.MethodGet, "catalog-2", "", 1, http.StatusMethodNotAllowed, status{Kind: "Status", Status: "Failure", Reason: "MethodNotAllowed", Code: http.StatusMethodNotAllowed}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				store := &fakeStore{
					pods:    map[string]apiservertest.EvictedPod{"catalog-2": readyCopy()},
					budgets: []*apiservertest.Budget{observedBudget(3, 2, c.allowed)},
				}
				client := apiservertest.Start(t, store.evictions()).Client()

				got, answer := evict(t, client, c.method, c.pod, c.body)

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
		store := &fakeStore{
			pods:    map[string]apiservertest.EvictedPod{"catalog-1": readyCopy(), "catalog-2": readyCopy()},
			budgets: []*apiservertest.Budget{observedBudget(3, 2, 1)},
		}
		client := apiservertest.Start(t, store.evictions()).Client()

		codes := make(chan int, 2)
		var sent sync.WaitGroup
		for _, pod := range []string{"catalog-1", "catalog-2"} {
			sent.Go(func() {
				code, _ := evict(t, client, http.MethodPost, pod, evictionBody)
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
