//go:build !pod

package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

// A compromise whose step fails keeps the annotation, so the signer runs
// the procedure again after its wait, and a log line names the step.
func TestACompromiseThatFailsKeepsItsAnnotation(t *testing.T) {
	tests := []struct {
		name  string
		fault string
		log   string
	}{
		{"the Secret is not written", "PUT /api/v1/namespaces/liken-system/secrets", "writing the CA after a compromise"},
		{"a bundle is not published", "POST " + bundlesPath, "publishing the CA bundles after a compromise"},
		{"the members are not listed", "GET /api/v1/pods", "deleting the gossip members"},
		{"a member is not deleted", "DELETE /api/v1/namespaces/house/pods", "deleting the gossip members"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake := newGossipFake()
				settings := defaultGossipSettings()
				restartSigner(t, fake, settings)
				fake.addPod(memberPod("house-catalog-0", gossipCatalogStore, "node-a"))
				fake.setSecretAnnotation(caCompromisedAnnotation, "true")
				fake.setFaults(map[string]int{test.fault: http.StatusInternalServerError})

				f := startSigner(t, fake, settings, nil)

				if _, found := fake.secretAnnotation(caCompromisedAnnotation); !found {
					t.Error("the annotation was removed after a failed step")
				}
				if !strings.Contains(f.log.String(), test.log) {
					t.Errorf("log = %q, want %q", f.log.String(), test.log)
				}
				fake.setFaults(nil)
				time.Sleep(podcertificates.CARetryWait)
				synctest.Wait()
				if _, found := fake.secretAnnotation(caCompromisedAnnotation); found {
					t.Error("the procedure did not run again after its wait")
				}
			})
		})
	}
}

// The procedure posts its end only after the annotation is removed.
func TestACompromiseWhoseAnnotationCannotBeClearedPostsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := newGossipFake()
		settings := defaultGossipSettings()
		minted := restartSigner(t, fake, settings)
		fake.setSecretAnnotation(caCompromisedAnnotation, "true")
		fake.setSecretAnnotation(gossipCAAnnotationPrefix+"compromise-minted", minted)
		fake.setFaults(map[string]int{"PUT /api/v1/namespaces/liken-system/secrets": http.StatusInternalServerError})

		restartSigner(t, fake, settings)

		if got, _ := fake.secretAnnotation(gossipCAAnnotationPrefix + "compromise-minted"); got != minted {
			t.Errorf("minted = %q, want the same CA %s", got, minted)
		}
		for _, event := range fake.postedAbout("Secret/" + gossipCASecret) {
			if event.Reason == "GossipCACompromiseHandled" {
				t.Error("the procedure posted its end before the annotation was removed")
			}
		}
	})
}

// A refusal the API server will not record on the pod still posts its
// Event, and the request stays refused.
func TestARefusalThatCannotBeRecordedStillPostsItsEvent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, pod := signOne(t, true, "node-a", map[string]string{gossipStoreAnnotation: string(gossipProgressStore)},
			func(fake *gossipFake, _ *Pod) {
				fake.faults = map[string]int{"PATCH /api/v1/namespaces/house/pods": http.StatusInternalServerError}
			})

		if !strings.Contains(f.log.String(), "recording the refused certificate") {
			t.Errorf("log = %q, want a line about the record", f.log.String())
		}
		if len(f.fake.postedAbout("Pod/"+pod.Metadata.Name)) != 1 {
			t.Error("the refusal posted no Event")
		}
	})
}

// The signer neither publishes nor signs from a CA that it could not
// read or write, and a log line names the step.
func TestTheCAIsNotUsedWhenItCannotBeReadOrWritten(t *testing.T) {
	tests := []struct {
		name, fault, log string
	}{
		{"read", "GET /api/v1/namespaces/liken-system/secrets", "reading the CA"},
		{"written", "POST /api/v1/namespaces/liken-system/secrets", "writing the CA"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake := newGossipFake()
				fake.faults = map[string]int{test.fault: http.StatusInternalServerError}

				f := startSigner(t, fake, defaultGossipSettings(), nil)

				if !strings.Contains(f.log.String(), test.log) || len(fake.bundleNames()) != 0 {
					t.Errorf("log = %q, bundles = %v; want a log line and no bundle", f.log.String(), fake.bundleNames())
				}
			})
		})
	}
}

// The process's signer reads its requests, bundles, and Secret from
// watches, and its pods from the operator's own. A cluster that serves
// none of the three kinds leaves the requests not served.
func TestTheProcessSignerReadsItsWatches(t *testing.T) {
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

		signer := o.startGossipSigner(ctx, client, watched)
		synctest.Wait()

		if signer.served() {
			t.Error("the signer reports the requests served on a cluster that serves none")
		}
		if _, err := signer.Authority(); err == nil {
			t.Error("the signer has a CA on a cluster that serves no bundles")
		}
		cancel()
		synctest.Wait()
	})
}
