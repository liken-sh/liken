//go:build !pod

package main

// The gossip CA keeps the names that each existing cluster has: the
// Secret library-gossip-ca, the annotations that start with
// library.liken.sh/gossip-ca-, the Events that start with Gossip, and the
// bundle label. So a rotation or a compromise procedure in progress
// during an upgrade continues.

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	certificatesv1 "k8s.io/api/certificates/v1"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

// caStep is the step the Secret records.
func (f *gossipFake) caStep() string {
	step, _ := f.secretAnnotation(gossipCAAnnotationPrefix + "step")
	return step
}

// restartSigner runs one signer over the fake until its round ends, and
// then stops it, as a restart of the operator does. It answers the
// serial of the CA that the signer signed from.
func restartSigner(t *testing.T, fake *gossipFake, settings gossipSettings) string {
	t.Helper()
	f := stoppedSigner(t, fake, settings, nil)
	ctx, stop := context.WithCancel(t.Context())
	go f.signer.Run(ctx)
	synctest.Wait()
	stop()
	synctest.Wait()
	authority, err := f.signer.Authority()
	if err != nil {
		return ""
	}
	return authority.Issuing.Serial()
}

func TestTheSignerMintsACAOfEachKeyTypeAndPublishesItsBundle(t *testing.T) {
	for _, keyType := range []string{podcertificates.MLDSA87, podcertificates.ECDSAP384} {
		t.Run(keyType, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake := newGossipFake()
				settings := defaultGossipSettings()
				settings.caKeyType = keyType

				f := startSigner(t, fake, settings, nil)

				authority, err := f.signer.Authority()
				if err != nil {
					t.Fatal(err)
				}
				if got := authority.Issuing.Certificate.PublicKeyAlgorithm.String(); (keyType == podcertificates.ECDSAP384) != (got == "ECDSA") {
					t.Errorf("key algorithm = %s, want %s", got, keyType)
				}
				want := []string{"library.liken.sh:gossip:" + authority.Issuing.Serial()}
				if got := fake.bundleNames(); !slices.Equal(got, want) {
					t.Errorf("bundles = %v, want %v", got, want)
				}
				if label := fake.bundles[want[0]].Labels[gossipBundleLabelKey]; label != gossipBundleLabelValue {
					t.Errorf("bundle label = %q, want %s", label, gossipBundleLabelValue)
				}
				if got := fake.caStep(); got != podcertificates.StepSteady {
					t.Errorf("library.liken.sh/gossip-ca-step = %q, want Steady", got)
				}
				if events := fake.postedAbout("Secret/" + gossipCASecret); len(events) != 1 || events[0].Reason != "GossipCAMinted" {
					t.Errorf("Events = %+v, want GossipCAMinted", events)
				}
			})
		})
	}
}

// A rotation keeps both CAs in the bundles until the old CA's last leaf
// has expired, and signs from the old CA until the bundle has reached the
// pods. A restart of the operator, which is a new signer over the same
// Secret, continues it.
func TestARotationKeepsBothCAsUntilTheLastOldLeafExpiresAndSurvivesARestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := newGossipFake()
		settings := defaultGossipSettings()
		first := restartSigner(t, fake, settings)
		old := fake.bundleNames()

		steps := []struct {
			name    string
			wait    time.Duration
			step    string
			bundles int
			reason  string
			oldCA   bool
		}{
			{"renewal at two thirds of the CA's life", settings.caLifetime * 2 / 3, podcertificates.StepPublishing, 2, "GossipCARotationStarted", true},
			{"the bundle has reached the pods", settings.bundlePropagation, podcertificates.StepRetiring, 2, "GossipCAIssuingFromNew", false},
			{"the last old leaf has expired", settings.leafLifetime + time.Minute, podcertificates.StepSteady, 1, "GossipCARetired", false},
		}
		for _, step := range steps {
			time.Sleep(step.wait)
			serial := restartSigner(t, fake, settings)
			if got := fake.caStep(); got != step.step {
				t.Fatalf("%s: step = %s, want %s", step.name, got, step.step)
			}
			if got := fake.bundleNames(); len(got) != step.bundles {
				t.Fatalf("%s: bundles = %v, want %d", step.name, got, step.bundles)
			}
			if (serial == first) != step.oldCA {
				t.Errorf("%s: signing from the old CA = %v, want %v", step.name, serial == first, step.oldCA)
			}
			events := fake.postedAbout("Secret/" + gossipCASecret)
			if events[len(events)-1].Reason != step.reason {
				t.Errorf("%s: last Event = %+v, want %s", step.name, events[len(events)-1], step.reason)
			}
		}
		if slices.Equal(fake.bundleNames(), old) {
			t.Error("the bundle after the rotation is the old CA's")
		}
	})
}

// The kubelets can write only a bundle that exists, so the signer signs
// from a new CA only after its bundle is published, however long the
// propagation wait has been.
func TestARotationWaitsForTheNewCAsBundle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := newGossipFake()
		settings := defaultGossipSettings()
		restartSigner(t, fake, settings)
		fake.setFaults(map[string]int{"POST " + bundlesPath: http.StatusInternalServerError})

		time.Sleep(settings.caLifetime * 2 / 3)
		restartSigner(t, fake, settings)
		time.Sleep(settings.bundlePropagation)
		restartSigner(t, fake, settings)

		if got := fake.caStep(); got != podcertificates.StepPublishing {
			t.Errorf("step = %s with the new CA in no bundle (%v), want Publishing", got, fake.bundleNames())
		}
	})
}

func TestAChangedKeyTypeOrADeletedSecretStartsARotation(t *testing.T) {
	tests := []struct {
		name   string
		change func(*gossipFake, *gossipSettings)
	}{
		{"a new key type", func(_ *gossipFake, settings *gossipSettings) { settings.caKeyType = podcertificates.ECDSAP384 }},
		{"a deleted Secret", func(fake *gossipFake, _ *gossipSettings) { fake.secret = nil }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake := newGossipFake()
				settings := defaultGossipSettings()
				restartSigner(t, fake, settings)
				test.change(fake, &settings)

				restartSigner(t, fake, settings)

				if got := fake.caStep(); got != podcertificates.StepPublishing {
					t.Errorf("step = %s, want Publishing", got)
				}
				if got := fake.bundleNames(); len(got) != 2 {
					t.Errorf("bundles = %v, want the old CA and the new", got)
				}
			})
		})
	}
}

func TestACompromiseRemovesTheOldCAAndDeletesEveryMember(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := newGossipFake()
		settings := defaultGossipSettings()
		restartSigner(t, fake, settings)
		old := fake.bundleNames()
		for _, pod := range []*Pod{
			memberPod("house-catalog-0", gossipCatalogStore, "node-a"),
			memberPod("house-progress-0", gossipProgressStore, "node-b"),
			memberPod("walk-abc", gossipCatalogStore, "node-b"),
			{Metadata: ObjectMeta{Name: "unrelated", Namespace: testLibraryNamespace}},
			{Metadata: ObjectMeta{Name: "not-built", Namespace: testLibraryNamespace,
				Labels: map[string]string{memberLabelKey: memberLabelValue}}},
			plaintextMember("plaintext"),
		} {
			fake.addPod(pod)
		}
		fake.setSecretAnnotation(caCompromisedAnnotation, "true")

		restartSigner(t, fake, settings)

		if got := fake.bundleNames(); len(got) != 1 || got[0] == old[0] {
			t.Errorf("bundles = %v, want one new CA in place of %v", got, old)
		}
		for _, name := range []string{"house-catalog-0", "house-progress-0", "walk-abc"} {
			if fake.heldPod(testLibraryNamespace, name) != nil {
				t.Errorf("the member %s was not deleted", name)
			}
		}
		for _, name := range []string{"unrelated", "not-built", "plaintext"} {
			if fake.heldPod(testLibraryNamespace, name) == nil {
				t.Errorf("the pod %s, which has no certificate the operator issued, was deleted", name)
			}
		}
		if _, found := fake.secretAnnotation(caCompromisedAnnotation); found {
			t.Error("the compromise annotation is still on the Secret")
		}
		events := fake.postedAbout("Secret/" + gossipCASecret)
		if last := events[len(events)-1]; last.Reason != "GossipCACompromiseHandled" || last.Type != "Warning" {
			t.Errorf("last Event = %+v, want a Warning GossipCACompromiseHandled", last)
		}
	})
}

// plaintextMember is a member that an operator from before plan 104
// built, whose agent has no certificate volume.
func plaintextMember(name string) *Pod {
	pod := memberPod(name, gossipCatalogStore, "node-a")
	pod.Spec.Volumes = nil
	pod.Spec.Containers = []Container{{Name: catalogContainer}}
	return pod
}

// The procedure records its start only once the bundles no longer have
// the old CA, so a pod created after the start cannot trust the old CA.
func TestACompromiseStartsOnlyOnceTheOldCAIsUntrusted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := newGossipFake()
		settings := defaultGossipSettings()
		restartSigner(t, fake, settings)
		fake.setSecretAnnotation(caCompromisedAnnotation, "true")
		fake.setFaults(map[string]int{"DELETE " + bundlesPath: http.StatusInternalServerError})

		restartSigner(t, fake, settings)

		if started, _ := fake.secretAnnotation(gossipCAAnnotationPrefix + "compromise-started"); started != "" {
			t.Errorf("started = %s while the old CA is still published", started)
		}
		fake.setFaults(nil)
		restartSigner(t, fake, settings)
		if _, found := fake.secretAnnotation(caCompromisedAnnotation); found {
			t.Error("the procedure did not finish once the bundles changed")
		}
	})
}

// The procedure records when it started, so a run that continues it
// deletes no pod created after that, which already has the new CA. The
// signer signs from the new CA while the deletes are not done.
func TestACompromiseDeletesOnlyThePodsFromBeforeIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := newGossipFake()
		settings := defaultGossipSettings()
		restartSigner(t, fake, settings)
		before := memberPod("house-catalog-0", gossipCatalogStore, "node-a")
		before.Metadata.CreationTimestamp = time.Now().Add(-time.Hour)
		fake.addPod(before)
		fake.setSecretAnnotation(caCompromisedAnnotation, "true")
		fake.setFaults(map[string]int{"DELETE /api/v1/namespaces/house/pods": http.StatusInternalServerError})
		f := startSigner(t, fake, settings, nil)

		time.Sleep(time.Minute)
		after := memberPod("house-catalog-1", gossipCatalogStore, "node-a")
		after.Metadata.CreationTimestamp = time.Now()
		fake.addPod(after)
		fake.addRequest(certificateRequest(t, "request-1", after, "node-a", catalogAnnotations()))
		fake.setFaults(nil)
		f.settle()

		if fake.heldPod(testLibraryNamespace, before.Metadata.Name) != nil {
			t.Error("the pod from before the compromise was not deleted")
		}
		if fake.heldPod(testLibraryNamespace, after.Metadata.Name) == nil {
			t.Error("the pod created after the compromise started was deleted")
		}
		if kind, _ := requestConditionOf(fake.request(testLibraryNamespace, "request-1")); kind != certificatesv1.PodCertificateRequestConditionTypeIssued {
			t.Errorf("condition = %q, want Issued from the new CA", kind)
		}
		if !strings.Contains(f.log.String(), "deleting the gossip members") {
			t.Errorf("log = %q, want a line about the failed deletes", f.log.String())
		}
	})
}

// An operator that stopped after it minted the CA for a compromise, and
// before it finished, recorded the CA's serial in
// library.liken.sh/gossip-ca-compromise-minted. The next run continues
// with that CA and mints no second one.
func TestACompromiseInterruptedByARestartContinuesWithTheSameCA(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := newGossipFake()
		settings := defaultGossipSettings()
		minted := restartSigner(t, fake, settings)
		fake.setSecretAnnotation(caCompromisedAnnotation, "true")
		fake.setSecretAnnotation(gossipCAAnnotationPrefix+"compromise-minted", minted)

		if again := restartSigner(t, fake, settings); again != minted {
			t.Errorf("the run after the restart signs from %s, want the CA %s minted for the compromise", again, minted)
		}
		if _, found := fake.secretAnnotation(caCompromisedAnnotation); found {
			t.Error("the procedure did not finish")
		}
	})
}
