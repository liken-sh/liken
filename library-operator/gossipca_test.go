//go:build !pod

package main

import (
	"crypto/x509"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	certificatesv1 "k8s.io/api/certificates/v1"
)

// caStep is the step the Secret records.
func (f *gossipFake) caStep() string {
	f.mutex.Lock()
	defer f.mutex.Unlock()
	if f.secret == nil {
		return ""
	}
	return f.secret.Annotations[caStepAnnotation]
}

func TestTheAuthorityMintsACAOfEachKeyTypeAndPublishesItsBundle(t *testing.T) {
	for _, keyType := range []string{caKeyMLDSA87, caKeyECDSAP384} {
		t.Run(keyType, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake := newGossipFake()
				settings := defaultGossipSettings()
				settings.caKeyType = keyType
				authority := testAuthority(t, fake, settings, nil)

				authority.round(t.Context(), time.Now())
				synctest.Wait()

				if got := caKeyType(authority.ca.issuing.cert); got != keyType {
					t.Errorf("key type = %s, want %s", got, keyType)
				}
				want := []string{bundleName(authority.ca.issuing.serial())}
				if got := fake.bundleNames(); !slices.Equal(got, want) {
					t.Errorf("bundles = %v, want %v", got, want)
				}
				if !strings.HasPrefix(want[0], "library.liken.sh:gossip:") {
					t.Errorf("bundle name %s does not start with the signer name", want[0])
				}
				if events := fake.postedAbout("Secret/" + gossipCASecret); len(events) != 1 || events[0].Reason != reasonCAMinted {
					t.Errorf("Events = %+v, want GossipCAMinted", events)
				}
			})
		})
	}
}

// A rotation keeps both CAs in the bundles until the old CA's last leaf
// has expired, and a restart of the operator, which is a new authority
// over the same Secret, continues it.
func TestARotationKeepsBothCAsUntilTheLastOldLeafExpiresAndSurvivesARestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := newGossipFake()
		settings := defaultGossipSettings()
		start := time.Now()
		testAuthority(t, fake, settings, nil).round(t.Context(), start)
		old := fake.bundleNames()

		steps := []struct {
			name    string
			at      time.Time
			step    string
			bundles int
			reason  string
		}{
			{"renewal at two thirds of the CA's life", start.Add(settings.caLifetime * 2 / 3), caPublishing, 2, reasonCARotationStarted},
			{"the bundle has reached the pods", start.Add(settings.caLifetime*2/3 + settings.bundlePropagation), caRetiring, 2, reasonCAIssuingFromNew},
			{"the last old leaf has expired", start.Add(settings.caLifetime*2/3 + settings.bundlePropagation + settings.leafLifetime + clockSkew), caSteady, 1, reasonCARetired},
		}
		for _, step := range steps {
			// Each step runs on a new authority, as after a restart.
			authority := testAuthority(t, fake, settings, nil)
			authority.round(t.Context(), step.at)
			synctest.Wait()
			if got := fake.caStep(); got != step.step {
				t.Fatalf("%s: step = %s, want %s", step.name, got, step.step)
			}
			if got := fake.bundleNames(); len(got) != step.bundles {
				t.Fatalf("%s: bundles = %v, want %d", step.name, got, step.bundles)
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

func TestTheSignerSignsFromTheOldCAUntilTheBundleHasReachedThePods(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := newGossipFake()
		settings := defaultGossipSettings()
		start := time.Now()
		authority := testAuthority(t, fake, settings, nil)
		authority.round(t.Context(), start)
		first := authority.ca.issuing.serial()

		authority.round(t.Context(), start.Add(settings.caLifetime*2/3))
		if got := authority.ca.issuing.serial(); got != first {
			t.Errorf("issuing CA while publishing = %s, want the old CA %s", got, first)
		}
		authority.round(t.Context(), start.Add(settings.caLifetime*2/3+settings.bundlePropagation))
		if got := authority.ca.issuing.serial(); got == first {
			t.Error("the issuing CA after the wait is still the old CA")
		}
	})
}

func TestAChangedKeyTypeOrADeletedSecretStartsARotation(t *testing.T) {
	tests := []struct {
		name   string
		change func(*gossipFake, *gossipSettings)
	}{
		{"a new key type", func(_ *gossipFake, settings *gossipSettings) { settings.caKeyType = caKeyECDSAP384 }},
		{"a deleted Secret", func(fake *gossipFake, _ *gossipSettings) { fake.secret = nil }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fake := newGossipFake()
				settings := defaultGossipSettings()
				testAuthority(t, fake, settings, nil).round(t.Context(), time.Now())
				test.change(fake, &settings)

				testAuthority(t, fake, settings, nil).round(t.Context(), time.Now())

				if got := fake.caStep(); got != caPublishing {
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
		testAuthority(t, fake, settings, nil).round(t.Context(), time.Now())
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
			fake.pods[testLibraryNamespace+"/"+pod.Metadata.Name] = pod
		}
		fake.secret.Annotations[caCompromisedAnnotation] = "true"

		testAuthority(t, fake, settings, nil).round(t.Context(), time.Now())
		synctest.Wait()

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
				t.Errorf("the pod %s, which holds no certificate the operator issued, was deleted", name)
			}
		}
		if _, held := fake.secret.Annotations[caCompromisedAnnotation]; held {
			t.Error("the compromise annotation is still on the Secret")
		}
		events := fake.postedAbout("Secret/" + gossipCASecret)
		if last := events[len(events)-1]; last.Reason != reasonCACompromiseHandled || last.Type != "Warning" {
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

// The procedure records its start only once the bundles no longer hold
// the old CA, so a pod created after the start cannot trust the old CA.
func TestACompromiseStartsOnlyOnceTheOldCAIsUntrusted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := newGossipFake()
		settings := defaultGossipSettings()
		testAuthority(t, fake, settings, nil).round(t.Context(), time.Now())
		fake.secret.Annotations[caCompromisedAnnotation] = "true"
		fake.faults = map[string]int{"DELETE " + bundlesPath: http.StatusInternalServerError}

		testAuthority(t, fake, settings, nil).round(t.Context(), time.Now())

		if started := fake.secret.Annotations[caCompromiseStartedAnnot]; started != "" {
			t.Errorf("started = %s while the old CA is still published", started)
		}
		fake.faults = nil
		testAuthority(t, fake, settings, nil).round(t.Context(), time.Now())
		if _, held := fake.secret.Annotations[caCompromisedAnnotation]; held {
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
		testAuthority(t, fake, settings, nil).round(t.Context(), time.Now())
		before := memberPod("house-catalog-0", gossipCatalogStore, "node-a")
		before.Metadata.CreationTimestamp = time.Now().Add(-time.Hour)
		fake.pods[testLibraryNamespace+"/"+before.Metadata.Name] = before
		fake.secret.Annotations[caCompromisedAnnotation] = "true"
		fake.faults = map[string]int{"DELETE /api/v1/namespaces/house/pods": http.StatusInternalServerError}
		authority := testAuthority(t, fake, settings, nil)
		authority.round(t.Context(), time.Now())

		time.Sleep(time.Minute)
		after := memberPod("house-catalog-1", gossipCatalogStore, "node-a")
		after.Metadata.CreationTimestamp = time.Now()
		fake.pods[testLibraryNamespace+"/"+after.Metadata.Name] = after
		fake.requests[testLibraryNamespace+"/request-1"] = certificateRequest(t, "request-1", after, "node-a", catalogAnnotations())
		fake.faults = nil
		authority.round(t.Context(), time.Now())

		if fake.heldPod(testLibraryNamespace, before.Metadata.Name) != nil {
			t.Error("the pod from before the compromise was not deleted")
		}
		if fake.heldPod(testLibraryNamespace, after.Metadata.Name) == nil {
			t.Error("the pod created after the compromise started was deleted")
		}
		if kind, _ := requestConditionOf(fake.request(testLibraryNamespace, "request-1")); kind != certificatesv1.PodCertificateRequestConditionTypeIssued {
			t.Errorf("condition = %q, want Issued from the new CA", kind)
		}
	})
}

// A restart in the middle of the procedure, after the new CA is written
// and before the pods are deleted, mints no second CA.
func TestACompromiseInterruptedByARestartContinuesWithTheSameCA(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		settings := defaultGossipSettings()
		first, changed, err := handleCompromise(caState{}, settings, time.Now())
		if err != nil || !changed {
			t.Fatalf("handleCompromise = %v %v", changed, err)
		}
		again, changed, err := handleCompromise(first, settings, time.Now())
		if err != nil || changed || again.issuing.serial() != first.issuing.serial() {
			t.Errorf("the second run minted again: changed %v, serial %s, want %s", changed, again.issuing.serial(), first.issuing.serial())
		}
	})
}

func TestTheCAStateSurvivesTheSecret(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	issuing, err := mintCA(caKeyMLDSA87, time.Hour*24, now)
	if err != nil {
		t.Fatal(err)
	}
	next, err := mintCA(caKeyECDSAP384, time.Hour*24, now)
	if err != nil {
		t.Fatal(err)
	}
	state := caState{step: caPublishing, issuing: issuing, next: next, retired: []*x509.Certificate{issuing.cert}, publishedAt: now}
	data, annotations, err := state.encode(map[string]string{"kept": "yes"})
	if err != nil {
		t.Fatal(err)
	}
	read, err := decodeCAState(data, annotations)
	if err != nil {
		t.Fatal(err)
	}
	if read.step != caPublishing || read.issuing.serial() != issuing.serial() || read.next.serial() != next.serial() ||
		len(read.retired) != 1 || !read.publishedAt.Equal(now) || annotations["kept"] != "yes" {
		t.Errorf("read %+v, want the state written", read)
	}
}

func TestASecretTheOperatorCannotReadIsRefused(t *testing.T) {
	tests := []struct {
		name        string
		data        map[string][]byte
		annotations map[string]string
	}{
		{"a certificate that is not PEM", map[string][]byte{caIssuingCertKey: []byte("x"), caIssuingKeyKey: []byte("x")}, nil},
		{"a key that is not PEM", map[string][]byte{caIssuingCertKey: nil, caIssuingKeyKey: []byte("x")}, nil},
		{"a time that does not parse", nil, map[string]string{caRetireAtAnnot: "soon"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := decodeCAState(test.data, test.annotations); err == nil {
				t.Error("the Secret was read")
			}
		})
	}
}
