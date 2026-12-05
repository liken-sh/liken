package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/election"
	"github.com/liken-sh/liken/kubernetes/election/electiontest"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/events/eventstest"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
)

// mayUse answers each ServiceAccount's permission from a map, or the
// error.
func mayUse(permitted map[string]bool, err error) func(context.Context, string, string) (bool, error) {
	return func(_ context.Context, namespace, account string) (bool, error) {
		return permitted[namespace+"/"+account], err
	}
}

// The signer gives a capture pod a serving leaf for its node alone, a
// permitted pod a client leaf, and no leaf to audio-api's own pods.
func TestTheSignerIssuesEachPodItsOwnLeaf(t *testing.T) {
	cases := []struct {
		name      string
		namespace string
		account   string
		want      podcertificates.Decision
	}{
		{"a capture pod", "liken-system", captureServiceAccount, podcertificates.Issue(podcertificates.ServiceAccountLeaf(
			"audio.liken.sh", "liken-system", "audio-capture", "node-1.audio-capture"))},
		{"a permitted client", "default", "listener", podcertificates.Issue(podcertificates.ServiceAccountLeaf(
			"audio.liken.sh", "default", "listener"))},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			decide := apiDecision{namespace: "liken-system", mayUse: mayUse(map[string]bool{"default/listener": true}, nil)}.decide
			pod := podcertificatestest.Pod(c.namespace, "pod-a", c.account, apiSignerName)
			got := decide(t.Context(), podcertificatestest.Request(pod, apiSignerName), pod)
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("the signer decided %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestTheSignerRefusesWhatItMustNotSign(t *testing.T) {
	cases := []struct {
		name      string
		namespace string
		account   string
		mayUse    func(context.Context, string, string) (bool, error)
		reason    string
	}{
		{"audio-api itself", "liken-system", apiServiceAccount, mayUse(nil, nil), denySignedInMemory},
		{"a ServiceAccount with no binding", "default", "listener", mayUse(nil, nil), denyNotPermitted},
		{"a capture ServiceAccount of another namespace", "default", captureServiceAccount, mayUse(nil, nil), denyNotPermitted},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pod := podcertificatestest.Pod(c.namespace, "pod-a", c.account, apiSignerName)
			got := apiDecision{namespace: "liken-system", mayUse: c.mayUse}.decide(t.Context(),
				podcertificatestest.Request(pod, apiSignerName), pod)
			if reason := reflect.ValueOf(got).FieldByName("reason").String(); reason != c.reason {
				t.Errorf("the signer refused with %q, want %q", reason, c.reason)
			}
		})
	}
}

func TestASignerThatCannotAskTheAPIServerTriesAgain(t *testing.T) {
	pod := podcertificatestest.Pod("default", "pod-a", "listener", apiSignerName)
	got := apiDecision{namespace: "liken-system", mayUse: mayUse(nil, errors.New("connection refused"))}.decide(
		t.Context(), podcertificatestest.Request(pod, apiSignerName), pod)
	if retry := reflect.ValueOf(got).FieldByName("retry"); retry.IsNil() {
		t.Errorf("the signer decided %+v, want a retry", got)
	}
}

// After a compromise the API deletes each capture pod that was created
// before the compromise started, so the DaemonSet creates it again with
// a leaf of the new CA, and asks a person to delete the client pods.
func TestACompromiseReplacesTheCapturePodsCreatedBeforeIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := time.Now()
		recorded := &eventstest.Events{}
		var mu sync.Mutex
		var deleted []string
		pods := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodDelete {
				deleted = append(deleted, r.URL.Path)
				_, _ = w.Write([]byte(`{}`))
				return
			}
			if r.URL.Query().Get("labelSelector") != captureSelector {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(corev1.PodList{Items: []corev1.Pod{
				{ObjectMeta: metav1.ObjectMeta{Name: "audio-capture-old", CreationTimestamp: metav1.NewTime(started.Add(-time.Hour))}},
				{ObjectMeta: metav1.ObjectMeta{Name: "audio-capture-new", CreationTimestamp: metav1.NewTime(started.Add(time.Minute))}},
			}})
		})
		server := apiservertest.Start(t, recorded.Around(pods))
		client := apiclient.New(apiservertest.Host, server.Client(), "")
		recorder := events.New(t.Context(), client, apiComponent, events.Options{Log: io.Discard})
		secret := events.ObjectReference{APIVersion: "v1", Kind: "Secret", Namespace: "liken-system", Name: apiCASecret}

		said, err := apiCompromise{client: client, recorder: recorder, namespace: "liken-system"}.compromised(t.Context(), secret, started)
		if err != nil {
			t.Fatalf("handling the compromise: %v", err)
		}
		synctest.Wait()
		if want := []string{"/api/v1/namespaces/liken-system/pods/audio-capture-old"}; !slices.Equal(deleted, want) {
			t.Errorf("the API deleted %v, want %v", deleted, want)
		}
		if said != "audio-api deleted 1 capture pods" {
			t.Errorf("the Event's sentence is %q", said)
		}
		written := recorded.List()
		if len(written) != 1 || written[0].Reason != reasonCACompromiseRestartPods {
			t.Errorf("the API posted %+v, want one %s Event", written, reasonCACompromiseRestartPods)
		}
	})
}

// A replica that cannot renew the Lease, for example while the API
// server restarts, stops its signer and competes again. The process
// keeps running, so the taps it serves continue.
func TestALostLeaseEndsOnlyTheSignersTerm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lease := electiontest.New(apiSignerLease, "liken-system")
		var mu sync.Mutex
		var holders []string
		campaign := signerCampaign{
			lease:     lease.Config(t),
			namespace: "liken-system",
			pod:       "audio-api-0",
			report:    func(line string) { t.Log(line) },
			term: func(ctx context.Context, lead *election.Lead) bool {
				mu.Lock()
				holders = append(holders, lead.Identity())
				mu.Unlock()
				<-ctx.Done()
				return true
			},
		}
		ctx, stop := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- campaign.run(ctx) }()
		time.Sleep(time.Second)

		lease.Refuse(http.MethodPut, http.StatusServiceUnavailable)
		time.Sleep(election.Duration)
		lease.Allow(http.MethodPut)
		time.Sleep(election.Duration + election.RetryPeriod)
		synctest.Wait()

		mu.Lock()
		terms := slices.Clone(holders)
		mu.Unlock()
		if len(terms) != 2 || terms[0] == terms[1] {
			t.Errorf("the replica held the Lease as %q, want two terms with different identities", terms)
		}
		if got := lease.Holder(); len(terms) == 0 || got != terms[len(terms)-1] {
			t.Errorf("the Lease names %q, want the second term %q", got, terms)
		}
		stop()
		if err := <-done; err != nil {
			t.Errorf("the campaign returned %v", err)
		}
		if got := lease.Holder(); got != "" {
			t.Errorf("the Lease names %q after the shutdown, want no holder", got)
		}
	})
}
