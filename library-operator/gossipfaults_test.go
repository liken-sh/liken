//go:build !pod

package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	certificatesv1 "k8s.io/api/certificates/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/dynamic"
)

// A compromise whose step fails keeps the annotation, so the next round
// runs the procedure again, and a log line names the step.
func TestACompromiseThatFailsKeepsItsAnnotation(t *testing.T) {
	tests := []struct {
		name  string
		fault string
		log   string
	}{
		{"the Secret is not written", "PUT /api/v1/namespaces/liken-system/secrets", "writing the gossip CA after a compromise"},
		{"a bundle is not published", "POST " + bundlesPath, "publishing the gossip CA bundles after a compromise"},
		{"the members are not listed", "GET /api/v1/pods", "deleting the gossip members after a compromise"},
		{"a member is not deleted", "DELETE /api/v1/namespaces/house/pods", "deleting the gossip members after a compromise"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake := newGossipFake()
				settings := defaultGossipSettings()
				testAuthority(t, fake, settings, nil).round(t.Context(), time.Now())
				pod := memberPod("house-catalog-0", gossipCatalogStore, "node-a")
				fake.pods[testLibraryNamespace+"/"+pod.Metadata.Name] = pod
				fake.secret.Annotations[caCompromisedAnnotation] = "true"
				fake.faults = map[string]int{test.fault: http.StatusInternalServerError}
				authority := testAuthority(t, fake, settings, nil)
				var log strings.Builder
				authority.log = &log

				authority.round(t.Context(), time.Now())

				if _, held := fake.secret.Annotations[caCompromisedAnnotation]; !held {
					t.Error("the annotation was removed after a failed step")
				}
				if next := authority.round(t.Context(), time.Now()); next.IsZero() {
					t.Error("a failed step set no time to try again")
				}
				if !strings.Contains(log.String(), test.log) {
					t.Errorf("log = %q, want %q", log.String(), test.log)
				}
			})
		})
	}
}

func TestACompromiseWhoseAnnotationCannotBeClearedPostsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := newGossipFake()
		settings := defaultGossipSettings()
		testAuthority(t, fake, settings, nil).round(t.Context(), time.Now())
		fake.secret.Annotations[caCompromisedAnnotation] = "true"
		// The minted CA is written, and the write that clears the
		// annotation fails, so a restart continues with the same CA.
		state, _ := decodeCAState(fake.secret.Data, fake.secret.Annotations)
		minted, _, _ := handleCompromise(state, settings, time.Now())
		data, annotations, _ := minted.encode(fake.secret.Annotations)
		fake.secret.Data, fake.secret.Annotations = data, annotations
		fake.faults = map[string]int{"PUT /api/v1/namespaces/liken-system/secrets": http.StatusInternalServerError}

		testAuthority(t, fake, settings, nil).round(t.Context(), time.Now())
		synctest.Wait()

		if got := fake.secret.Annotations[caCompromiseMintedAnnot]; got != minted.issuing.serial() {
			t.Errorf("minted = %q, want the same CA %s", got, minted.issuing.serial())
		}
		for _, event := range fake.postedAbout("Secret/" + gossipCASecret) {
			if event.Reason == reasonCACompromiseHandled {
				t.Error("the procedure posted its end before the annotation was removed")
			}
		}
	})
}

func TestTheBundlesFollowTheTrustedCAs(t *testing.T) {
	tests := []struct {
		name   string
		fault  string
		stale  bool
		wantOK bool
	}{
		{"a stale bundle is deleted", "", true, true},
		{"another signer's bundle is kept", "", false, true},
		{"a delete fails", "DELETE " + bundlesPath, true, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake := newGossipFake()
				authority := testAuthority(t, fake, defaultGossipSettings(), nil)
				issuing, err := mintCA(caKeyECDSAP384, time.Hour*24*30, time.Now())
				if err != nil {
					t.Fatal(err)
				}
				signer := gossipSignerName
				if !test.stale {
					signer = "example.com/other"
				}
				fake.bundles["old"] = certificatesv1.ClusterTrustBundle{ObjectMeta: metav1.ObjectMeta{Name: "old"},
					Spec: certificatesv1.ClusterTrustBundleSpec{SignerName: signer}}
				fake.faults = map[string]int{}
				if test.fault != "" {
					fake.faults[test.fault] = http.StatusInternalServerError
				}

				err = authority.syncBundles(t.Context(), caState{issuing: issuing})

				if (err == nil) != test.wantOK {
					t.Errorf("error = %v, want ok %v", err, test.wantOK)
				}
				_, kept := fake.bundles["old"]
				if wantKept := !test.stale || !test.wantOK; kept != wantKept {
					t.Errorf("old bundle kept = %v, want %v", kept, wantKept)
				}
			})
		})
	}
}

// A refusal the API server will not record on the pod still posts its
// Event, and the request stays refused.
func TestARefusalThatCannotBeRecordedStillPostsItsEvent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake, authority, pod := signingFixture(t, true)
		fake.faults = map[string]int{"PATCH /api/v1/namespaces/house/pods": http.StatusInternalServerError}
		fake.requests[testLibraryNamespace+"/request-1"] = certificateRequest(t, "request-1", pod, "node-a",
			map[string]string{gossipStoreAnnotation: string(gossipProgressStore)})
		var log strings.Builder
		authority.log = &log

		authority.round(t.Context(), time.Now())
		synctest.Wait()

		if !strings.Contains(log.String(), "recording the refused certificate") {
			t.Errorf("log = %q, want a line about the record", log.String())
		}
		if len(fake.postedAbout("Pod/"+pod.Metadata.Name)) != 1 {
			t.Error("the refusal posted no Event")
		}
	})
}

func TestTheCAIsNotReadWhileTheAPIServerFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := newGossipFake()
		fake.faults = map[string]int{"GET /api/v1/namespaces/liken-system/secrets": http.StatusInternalServerError}
		authority := testAuthority(t, fake, defaultGossipSettings(), nil)
		var log strings.Builder
		authority.log = &log

		now := time.Now()
		if next := authority.round(t.Context(), now); !next.Equal(now.Add(caRetryWait)) {
			t.Errorf("next = %s, want a retry after %s", next, caRetryWait)
		}

		if !strings.Contains(log.String(), "reading the gossip CA") || len(fake.bundleNames()) != 0 {
			t.Errorf("log = %q, bundles = %v; want a log line and no bundle", log.String(), fake.bundleNames())
		}
	})
}

func TestTheCAIsNotUsedWhenItCannotBeWritten(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := newGossipFake()
		fake.faults = map[string]int{"POST /api/v1/namespaces/liken-system/secrets": http.StatusInternalServerError}
		authority := testAuthority(t, fake, defaultGossipSettings(), nil)
		var log strings.Builder
		authority.log = &log

		authority.round(t.Context(), time.Now())

		if !strings.Contains(log.String(), "writing the gossip CA") || len(fake.bundleNames()) != 0 {
			t.Errorf("log = %q, bundles = %v; want a log line and no bundle", log.String(), fake.bundleNames())
		}
	})
}

// The process's authority reads its requests, bundles, and Secret from
// watches, and its pods from the operator's own. A cluster that serves
// none of the three kinds leaves it not ready and not served.
func TestTheProcessAuthorityReadsItsWatches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cluster := newFakeCluster()
		pod := memberPod("house-catalog-0", gossipCatalogStore, "node-a")
		cluster.pods[pod.Metadata.Name] = pod
		watched, _ := watchedCluster(t, cluster, nil)
		client, err := dynamic.NewForConfig(cluster.start(t).Config())
		if err != nil {
			t.Fatal(err)
		}
		o := testOperator(t, cluster)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		authority := o.startGossipAuthority(ctx, client, watched)
		synctest.Wait()

		if authority.ready() || authority.served() {
			t.Error("the authority is ready on a cluster that serves no bundles and no requests")
		}
		if len(authority.requests()) != 0 || len(authority.bundles()) != 0 {
			t.Error("the authority read objects nothing serves")
		}
		if _, found := authority.cachedPod(testLibraryNamespace, "absent"); found {
			t.Error("the authority found a pod nothing holds")
		}
		cancel()
		synctest.Wait()
	})
}
