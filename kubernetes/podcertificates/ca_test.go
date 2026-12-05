package podcertificates_test

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	certificatesv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

// restart starts a second signer, with the settings, on the objects of
// the first one's API server, as an operator that restarted.
func restart(t *testing.T, before *world, settings podcertificates.Settings) *world {
	w := newWorldOn(t, before.api)
	w.config.Settings = settings
	return w.start(t)
}

// A rotation goes through its steps on the CA's own deadlines, and an
// operator that restarts at any step continues from the step on the
// Secret. Each row restarts the operator after the row's wait, and
// checks the bundles and the Events that the restarted signer posts.
func TestTheCARotationContinuesAfterARestart(t *testing.T) {
	settings := podcertificates.DefaultSettings()
	renew := settings.CALifetime * 2 / 3
	cases := []struct {
		name        string
		before      time.Duration
		after       time.Duration
		wantStep    string
		wantBundles int
		wantEvents  string
	}{
		{"a restart while the new CA is published", renew, 0, podcertificates.StepPublishing, 2, ""},
		{"a restart that the propagation ends", renew, settings.BundlePropagation, podcertificates.StepRetiring, 2, "TestCAIssuingFromNew"},
		{"a restart in the middle of the propagation", renew + settings.BundlePropagation/2, settings.BundlePropagation / 2,
			podcertificates.StepRetiring, 2, "TestCAIssuingFromNew"},
		{"a restart that the old leaves outlive", renew + settings.BundlePropagation, settings.LeafLifetime + time.Minute,
			podcertificates.StepSteady, 1, "TestCARetired"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				first := startWorld(t)
				time.Sleep(c.before)
				synctest.Wait()
				first.stop()

				w := restart(t, first, settings)
				time.Sleep(c.after)
				synctest.Wait()
				secret := w.api.secret(namespace, secretName)
				if got := secret.Annotations[annotationPrefix+"step"]; got != c.wantStep {
					t.Errorf("the step is %q, want %q", got, c.wantStep)
				}
				if got := len(w.api.bundleNames()); got != c.wantBundles {
					t.Errorf("the bundles are %v, want %d", w.api.bundleNames(), c.wantBundles)
				}
				if got := w.reasons("Secret", secretName); got != c.wantEvents {
					t.Errorf("the restarted signer posted %q, want %q", got, c.wantEvents)
				}
			})
		})
	}
}

// After the propagation, the signer signs from the new CA.
func TestTheSignerSignsFromTheNewCAAfterThePropagation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		old, _ := w.signer.Authority()
		time.Sleep(w.config.Settings.CALifetime*2/3 + w.config.Settings.BundlePropagation)
		synctest.Wait()

		leaf := w.issuedLeaf(t, w.submit(t, clientPod("player-0")))
		if leaf.Issuer.CommonName == old.Issuing.Certificate.Subject.CommonName {
			t.Errorf("after the propagation the leaf comes from the old CA %s", leaf.Issuer.CommonName)
		}
	})
}

// A change of the key type and a deleted Secret each start a rotation.
// After a deletion, the CAs in the bundles stay trusted as retired CAs.
func TestAKeyTypeChangeOrADeletedSecretStartsARotation(t *testing.T) {
	cases := []struct {
		name      string
		keyType   string
		deleted   bool
		wantFirst string
	}{
		{"a change of the key type", podcertificates.ECDSAP384, false, "Published the new ECDSAP384 CA"},
		{"a deleted Secret", podcertificates.MLDSA87, true, "The Secret was deleted"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				first := startWorld(t)
				first.stop()
				if c.deleted {
					first.api.editSecret(namespace, secretName, nil)
				}
				settings := podcertificates.DefaultSettings()
				settings.CAKeyType = c.keyType
				w := restart(t, first, settings)

				if got := len(w.api.bundleNames()); got != 2 {
					t.Errorf("the bundles are %v, want the old CA and the new one", w.api.bundleNames())
				}
				posted := w.events.About("Secret", secretName)
				if len(posted) != 1 || posted[0].Reason != "TestCARotationStarted" || !strings.HasPrefix(posted[0].Message, c.wantFirst) {
					t.Errorf("the Secret has the Events %+v, want one TestCARotationStarted that starts %q", posted, c.wantFirst)
				}
			})
		})
	}
}

// After a person sets the compromise annotation, the bundles contain
// the new CA alone, the operator's function runs with the start, and
// the annotation is removed. Each step that the API server refuses is
// tried again after CARetryWait with the CA that the first try minted.
func TestACompromiseReplacesEveryCAAfterAnyRefusedStep(t *testing.T) {
	cases := []struct {
		name        string
		route       string
		nth         int
		failingFunc bool
	}{
		{name: "no refusal"},
		{name: "the write of the new CA", route: "PUT /api/v1/namespaces/liken-system/secrets/", nth: 1},
		{name: "the bundle of the new CA", route: "POST /apis/certificates.k8s.io/v1/clustertrustbundles", nth: 1},
		{name: "the write of the start", route: "PUT /api/v1/namespaces/liken-system/secrets/", nth: 2},
		{name: "the operator's function", failingFunc: true},
		{name: "the removal of the annotation", route: "PUT /api/v1/namespaces/liken-system/secrets/", nth: 3},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				failed := !c.failingFunc
				var started time.Time
				w.config.Compromised = func(_ context.Context, secret events.ObjectReference, at time.Time) (string, error) {
					if !failed {
						failed = true
						return "", errors.New("the API server refused the list of pods")
					}
					started = at
					return "Deleted 2 pods", nil
				}
				w.start(t)
				old := w.api.bundleNames()
				if c.route != "" {
					w.api.faultAt(c.route, http.StatusInternalServerError, c.nth)
				}
				w.api.editSecret(namespace, secretName, func(secret *corev1.Secret) { secret.Annotations[compromised] = "" })
				w.signer.Wake()
				time.Sleep(podcertificates.CARetryWait)
				synctest.Wait()

				bundles := w.api.bundleNames()
				if len(bundles) != 1 || bundles[0] == old[0] {
					t.Errorf("the bundles are %v, want one new CA in place of %v", bundles, old)
				}
				authority, _ := w.signer.Authority()
				if got := podcertificates.BundleName(signerName, authority.Issuing.Serial()); got != bundles[0] {
					t.Errorf("the signer signs from %s, and the bundle is %s, want the same CA", got, bundles[0])
				}
				secret := w.api.secret(namespace, secretName)
				if _, found := secret.Annotations[compromised]; found || started.IsZero() {
					t.Errorf("the Secret has the annotations %v and the function saw the start %v, want the annotation removed after a start",
						secret.Annotations, started)
				}
				posted := w.events.About("Secret", secretName)
				last := posted[len(posted)-1]
				if last.Type != "Warning" || last.Reason != "TestCACompromiseHandled" || !strings.HasSuffix(last.Message, ". Deleted 2 pods") {
					t.Errorf("the last Event is %s %s %q, want a Warning TestCACompromiseHandled with the function's sentence",
						last.Type, last.Reason, last.Message)
				}
			})
		})
	}
}

// A compromise with no function of the operator's ends with the new
// CA alone.
func TestACompromiseNeedsNoFunctionOfTheOperator(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		w.api.editSecret(namespace, secretName, func(secret *corev1.Secret) { secret.Annotations[compromised] = "" })
		w.signer.Wake()
		synctest.Wait()

		posted := w.events.About("Secret", secretName)
		if last := posted[len(posted)-1]; !strings.HasPrefix(last.Message, "Replaced every CA with the CA ") || strings.Contains(last.Message, ". ") {
			t.Errorf("the last Event says %q, want the new CA alone", last.Message)
		}
	})
}

// A Secret that the signer cannot read stops the signer, with nothing
// written, until a person corrects it. A replica cannot read it either.
func TestTheSignerDoesNotWriteASecretItCannotRead(t *testing.T) {
	cases := []struct {
		name string
		edit func(secret *corev1.Secret)
	}{
		{"an issuing certificate that is not PEM", func(s *corev1.Secret) { s.Data["issuing.crt"] = []byte("not PEM") }},
		{"an issuing certificate that does not parse", func(s *corev1.Secret) {
			s.Data["issuing.crt"] = []byte("-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n")
		}},
		{"two issuing certificates", func(s *corev1.Secret) {
			s.Data["issuing.crt"] = append(s.Data["issuing.crt"], s.Data["issuing.crt"]...)
		}},
		{"a key that is not PEM", func(s *corev1.Secret) { s.Data["issuing.key"] = []byte("not PEM") }},
		{"a key that does not parse", func(s *corev1.Secret) {
			s.Data["issuing.key"] = []byte("-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n")
		}},
		{"a key that cannot sign", func(s *corev1.Secret) {
			key, _ := ecdh.X25519().GenerateKey(rand.Reader)
			der, _ := x509.MarshalPKCS8PrivateKey(key)
			s.Data["issuing.key"] = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
		}},
		{"a next CA with no key", func(s *corev1.Secret) { s.Data["next.crt"] = s.Data["issuing.crt"] }},
		{"retired CAs that do not parse", func(s *corev1.Secret) {
			s.Data["retired.crt"] = []byte("-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n")
		}},
		{"a time that does not parse", func(s *corev1.Secret) { s.Annotations[annotationPrefix+"retire-at"] = "tomorrow" }},
		{"a step that the signer does not know", func(s *corev1.Secret) { s.Annotations[annotationPrefix+"step"] = "Rotating" }},
		{"a Steady step with only a next CA", func(s *corev1.Secret) {
			s.Data["next.crt"], s.Data["next.key"] = s.Data["issuing.crt"], s.Data["issuing.key"]
			delete(s.Data, "issuing.crt")
			delete(s.Data, "issuing.key")
		}},
		{"a Publishing step with no next CA", func(s *corev1.Secret) { s.Annotations[annotationPrefix+"step"] = podcertificates.StepPublishing }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				w.api.editSecret(namespace, secretName, c.edit)
				writes := w.api.count("PUT /api/v1/namespaces/liken-system/secrets/" + secretName)
				w.signer.Wake()
				time.Sleep(w.config.Settings.CALifetime)
				synctest.Wait()

				if got := w.api.count("PUT /api/v1/namespaces/liken-system/secrets/" + secretName); got != writes {
					t.Errorf("the signer wrote the Secret %d times, want none", got-writes)
				}
			})
		})
	}
}

// A refused read or write of the CA, or a refused bundle, is tried
// again after CARetryWait.
func TestARefusedStepOfTheCAIsTriedAgain(t *testing.T) {
	cases := []struct {
		name  string
		route string
	}{
		{"the read of the Secret", "GET /api/v1/namespaces/liken-system/secrets/"},
		{"the create of the Secret", "POST /api/v1/namespaces/liken-system/secrets"},
		{"the create of a bundle", "POST /apis/certificates.k8s.io/v1/clustertrustbundles"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.api.faultAt(c.route, http.StatusInternalServerError, 1)
				w.start(t)
				time.Sleep(podcertificates.CARetryWait)
				synctest.Wait()

				if w.api.secret(namespace, secretName) == nil || len(w.api.bundleNames()) != 1 {
					t.Errorf("after the retry the Secret exists: %v, and the bundles are %v, want both",
						w.api.secret(namespace, secretName) != nil, w.api.bundleNames())
				}
			})
		})
	}
}

// A key type that MintCA does not make leaves the signer with no CA,
// and it tries again after CARetryWait. In a compromise, the old CA
// stays until the signer can mint.
func TestASettingThatCannotMintLeavesTheCAAsItIs(t *testing.T) {
	cases := []struct {
		name       string
		compromise bool
	}{
		{"a first CA", false},
		{"a compromise", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				first := startWorld(t)
				first.stop()
				before := first.api.bundleNames()
				if c.compromise {
					first.api.editSecret(namespace, secretName, func(s *corev1.Secret) { s.Annotations[compromised] = "" })
				} else {
					first.api.editSecret(namespace, secretName, nil)
					for _, name := range before {
						first.api.mutex.Lock()
						delete(first.api.bundles, name)
						first.api.mutex.Unlock()
					}
				}
				settings := podcertificates.DefaultSettings()
				settings.CAKeyType = "RSA3072"
				w := restart(t, first, settings)
				time.Sleep(podcertificates.CARetryWait)
				synctest.Wait()

				if got := w.api.bundleNames(); c.compromise != slices.Equal(got, before) || (!c.compromise && len(got) != 0) {
					t.Errorf("the bundles are %v, want %v for a compromise and none for a first CA", got, before)
				}
			})
		})
	}
}

// The signer deletes each bundle of its signer that names no CA it
// trusts, tries a refused delete again, and leaves the bundles of other
// signers.
func TestTheSignerKeepsOnlyItsOwnBundles(t *testing.T) {
	cases := []struct {
		name        string
		bundle      certificatesv1.ClusterTrustBundle
		refuse      bool
		wantRemains bool
	}{
		{"a bundle of another signer", bundle("other.liken.sh:api:1", "other.liken.sh/api", "not PEM"), false, true},
		{"a bundle of the signer that does not parse", bundle("test.liken.sh:api:junk", signerName, "not PEM"), false, false},
		{"a refused delete", bundle("test.liken.sh:api:junk", signerName, "not PEM"), true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.api.putBundle(c.bundle)
				if c.refuse {
					w.api.faultAt("DELETE /apis/certificates.k8s.io/v1/clustertrustbundles/", http.StatusInternalServerError, 1)
				}
				w.start(t)
				time.Sleep(2 * podcertificates.CARetryWait)
				synctest.Wait()

				if got := slices.Contains(w.api.bundleNames(), c.bundle.Name); got != c.wantRemains {
					t.Errorf("the bundle %s remains: %v, want %v", c.bundle.Name, got, c.wantRemains)
				}
			})
		})
	}
}

func bundle(name, signer, trust string) certificatesv1.ClusterTrustBundle {
	return certificatesv1.ClusterTrustBundle{ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: certificatesv1.ClusterTrustBundleSpec{SignerName: signer, TrustBundle: trust}}
}

// A replica that is not the leader reads the CA from its Secret, and
// signs its own leaf, which verifies against the signer's bundles.
// Before the leader has a CA that signs, a replica reads none.
func TestAReplicaSignsItsOwnLeafFromTheSecret(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.config.Sources.Synced = func() bool { return false }
		w.start(t)
		if _, err := w.signer.Authority(); !errors.Is(err, podcertificates.ErrNoCA) {
			t.Errorf("before its first round the signer's Authority answered %v, want ErrNoCA", err)
		}
		if _, err := podcertificates.ReadAuthority(t.Context(), w.client, namespace, secretName, time.Hour); !errors.Is(err, podcertificates.ErrNoCA) {
			t.Errorf("before the leader minted the CA, ReadAuthority answered %v, want ErrNoCA", err)
		}
		w.stop()
		w = newWorldOn(t, w.api).start(t)

		authority, err := podcertificates.ReadAuthority(t.Context(), w.client, namespace, secretName, time.Hour)
		if err != nil {
			t.Fatalf("ReadAuthority: %v", err)
		}
		identity, err := authority.Identity(podcertificates.ServiceAccountLeaf("test.liken.sh", namespace, "test-api", "test-api"),
			time.Hour, time.Now())
		if err != nil {
			t.Fatalf("Identity: %v", err)
		}
		if _, err := identity.Leaf.Verify(x509.VerifyOptions{Roots: authority.Pool(), DNSName: "test-api"}); err != nil {
			t.Errorf("the replica's leaf does not verify against the CAs it read: %v", err)
		}
	})
}

// An operator that has the CA's Secret in its watch cache reads the
// leader's CA from that copy.
func TestAuthorityFromSecretReadsTheCopyOfTheSecret(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		leader, _ := w.signer.Authority()

		authority, err := podcertificates.AuthorityFromSecret(w.api.secret(namespace, secretName), time.Hour)
		if err != nil {
			t.Fatalf("AuthorityFromSecret: %v", err)
		}
		if authority.Issuing.Serial() != leader.Issuing.Serial() || authority.LeafLifetime != time.Hour {
			t.Errorf("AuthorityFromSecret read the CA %s with the leaf lifetime %s, want the leader's CA %s and 1h",
				authority.Issuing.Serial(), authority.LeafLifetime, leader.Issuing.Serial())
		}
		if _, err := podcertificates.AuthorityFromSecret(&corev1.Secret{}, time.Hour); !errors.Is(err, podcertificates.ErrNoCA) {
			t.Errorf("for a Secret with no CA, AuthorityFromSecret answered %v, want ErrNoCA", err)
		}
	})
}

// ReadAuthority answers ErrNoCA while a deleted Secret's new CA is only
// published, and passes on an error of the API server.
func TestReadAuthorityAnswersWhatTheSecretHas(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(t *testing.T, w *world)
		want    string
	}{
		{"a Secret with only the next CA", func(t *testing.T, w *world) {
			w.stop()
			w.api.editSecret(namespace, secretName, nil)
			restart(t, w, podcertificates.DefaultSettings()).stop()
		}, podcertificates.ErrNoCA.Error()},
		{"a Secret with a broken CA", func(_ *testing.T, w *world) {
			w.api.editSecret(namespace, secretName, func(s *corev1.Secret) { s.Data["issuing.crt"] = []byte("not PEM") })
		}, "reading the CA from the Secret liken-system/test-api-ca"},
		{"a refused read", func(_ *testing.T, w *world) {
			w.api.fault("GET /api/v1/namespaces/liken-system/secrets/", http.StatusInternalServerError)
		}, "the API server is unwell"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := startWorld(t)
				c.prepare(t, w)
				_, err := podcertificates.ReadAuthority(t.Context(), w.client, namespace, secretName, time.Hour)
				if err == nil || !strings.Contains(err.Error(), c.want) {
					t.Errorf("ReadAuthority answered %v, want %q", err, c.want)
				}
			})
		})
	}
}

// Identity and Sign refuse a leaf that they cannot sign, and a leaf
// ends no later than its CA.
func TestSignRefusesWhatItCannotSign(t *testing.T) {
	ca, err := podcertificates.MintCA(podcertificates.ECDSAP384, "test CA", 24*time.Hour, time.Now())
	if err != nil {
		t.Fatalf("MintCA: %v", err)
	}
	authority := &podcertificates.Authority{Issuing: ca, Trusted: []*x509.Certificate{ca.Certificate}, LeafLifetime: 12 * time.Hour}
	if _, err := authority.Identity(podcertificates.Leaf{URI: "%zz"}, time.Hour, time.Now()); err == nil {
		t.Errorf("Identity signed a leaf whose URI does not parse")
	}
	if _, err := authority.Sign("not a key", podcertificates.Leaf{}, time.Hour, time.Now()); err == nil {
		t.Errorf("Sign signed a value that is not a public key")
	}
	// The retirement of an old CA waits LeafLifetime for its last leaf,
	// so a leaf that the operator signs for itself lasts no longer.
	identity, err := authority.Identity(podcertificates.Leaf{CommonName: "test"}, 48*time.Hour, time.Now())
	if got := identity.Leaf.NotAfter.Sub(identity.Leaf.NotBefore); err != nil || got != 12*time.Hour {
		t.Errorf("a leaf of 48h from an authority whose LeafLifetime is 12h lasts %s (%v), want 12h", got, err)
	}
	authority.LeafLifetime = 0
	identity, err = authority.Identity(podcertificates.Leaf{CommonName: "test"}, 48*time.Hour, time.Now())
	if err != nil || !identity.Leaf.NotAfter.Equal(ca.Certificate.NotAfter) {
		t.Errorf("a leaf of 48h from a CA of 24h ends at %v (%v), want the CA's end %v", identity.Leaf.NotAfter, err, ca.Certificate.NotAfter)
	}
	if _, err := podcertificates.MintCA("RSA3072", "test CA", time.Hour, time.Now()); err == nil {
		t.Errorf("MintCA minted the key type RSA3072")
	}
}

func TestReadSettingsChecksTheLimitsOfEverySigner(t *testing.T) {
	cases := []struct {
		name   string
		values map[string]string
		want   string
	}{
		{"the defaults", map[string]string{}, ""},
		{"a P-384 CA", map[string]string{"CA_KEY_TYPE": "ECDSAP384", "BUNDLE_PROPAGATION": "5m"}, ""},
		{"an unknown key type", map[string]string{"CA_KEY_TYPE": "RSA3072"}, "CA_KEY_TYPE is \"RSA3072\""},
		{"a duration that does not parse", map[string]string{"CA_LIFETIME": "90 days"}, "CA_LIFETIME is \"90 days\""},
		{"a leaf under an hour", map[string]string{"CERTIFICATE_LIFETIME": "30m"}, "accepts from 1h to 2184h"},
		{"a CA under three leaves", map[string]string{"CA_LIFETIME": "300h"}, "at least 3 times"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := podcertificates.ReadSettings(func(name string) string { return c.values[name] },
				podcertificates.DefaultVariables, podcertificates.DefaultSettings())
			got := ""
			if err != nil {
				got = err.Error()
			}
			if !strings.Contains(got, c.want) || (c.want == "") != (err == nil) {
				t.Errorf("ReadSettings answered %q, want %q", got, c.want)
			}
		})
	}
}

func TestMaxExpirationSecondsIsTheLeafLifetime(t *testing.T) {
	if got := podcertificates.DefaultSettings().MaxExpirationSeconds(); got != 604800 {
		t.Errorf("MaxExpirationSeconds = %d, want 604800, the seconds of 168h", got)
	}
}

// The signer signs from a new CA only once its bundle is published, so
// a bundle that the API server keeps refusing holds the rotation in
// Publishing, and the signer tries the bundle again after CARetryWait.
func TestTheNewCASignsOnlyAfterItsBundleIsPublished(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := startWorld(t)
		settings := w.config.Settings
		w.api.fault("POST /apis/certificates.k8s.io/v1/clustertrustbundles", http.StatusInternalServerError)
		time.Sleep(settings.CALifetime*2/3 + 2*settings.BundlePropagation)
		synctest.Wait()
		if got := w.api.secret(namespace, secretName).Annotations[annotationPrefix+"step"]; got != podcertificates.StepPublishing {
			t.Errorf("while the bundle of the new CA is refused, the step is %q, want Publishing", got)
		}
		creates := w.api.count("POST /apis/certificates.k8s.io/v1/clustertrustbundles")
		if most := int(2*settings.BundlePropagation/podcertificates.CARetryWait) + 2; creates > most {
			t.Errorf("in %s the signer tried the bundle %d times, want at most %d, one each CARetryWait",
				2*settings.BundlePropagation, creates, most)
		}

		w.api.fault("POST /apis/certificates.k8s.io/v1/clustertrustbundles", 0)
		time.Sleep(podcertificates.CARetryWait)
		synctest.Wait()
		if got := w.api.secret(namespace, secretName).Annotations[annotationPrefix+"step"]; got != podcertificates.StepPublishing {
			t.Errorf("as soon as the bundle is published, the step is %q, want Publishing until the kubelets have had %s to write it",
				got, settings.BundlePropagation)
		}

		time.Sleep(settings.BundlePropagation)
		synctest.Wait()
		if got := w.api.secret(namespace, secretName).Annotations[annotationPrefix+"step"]; got != podcertificates.StepRetiring {
			t.Errorf("%s after the bundle is published, the step is %q, want Retiring", settings.BundlePropagation, got)
		}
	})
}

// A Secret that records no time for the bundle, as an older signer
// wrote it, waits the whole propagation from the time the signer first
// reads the bundle.
func TestAPublishingSecretWithNoBundleTimeWaitsTheWholePropagation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first := startWorld(t)
		settings := first.config.Settings
		time.Sleep(settings.CALifetime*2/3 + settings.BundlePropagation/2)
		synctest.Wait()
		first.stop()
		first.api.editSecret(namespace, secretName, func(secret *corev1.Secret) {
			delete(secret.Annotations, annotationPrefix+"bundle-seen-at")
		})

		w := restart(t, first, settings)
		time.Sleep(settings.BundlePropagation / 2)
		synctest.Wait()
		if got := w.api.secret(namespace, secretName).Annotations[annotationPrefix+"step"]; got != podcertificates.StepPublishing {
			t.Errorf("%s after the restart, the step is %q, want Publishing", settings.BundlePropagation/2, got)
		}
		time.Sleep(settings.BundlePropagation / 2)
		synctest.Wait()
		if got := w.api.secret(namespace, secretName).Annotations[annotationPrefix+"step"]; got != podcertificates.StepRetiring {
			t.Errorf("%s after the restart, the step is %q, want Retiring", settings.BundlePropagation, got)
		}
	})
}

// A compromise removes each old bundle that the API server has, also
// one that the operator's watch has not delivered yet.
func TestACompromiseRemovesBundlesThatTheWatchHasNotSeen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.config.Sources.Bundles = func() []certificatesv1.ClusterTrustBundle { return nil }
		w.start(t)
		old := w.api.bundleNames()
		w.api.editSecret(namespace, secretName, func(secret *corev1.Secret) { secret.Annotations[compromised] = "" })
		w.signer.Wake()
		synctest.Wait()

		if got := w.api.bundleNames(); len(got) != 1 || slices.Contains(got, old[0]) {
			t.Errorf("after the compromise the bundles are %v, want one new CA and not %v", got, old)
		}
	})
}
