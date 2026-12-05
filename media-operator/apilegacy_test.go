package main

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
)

func oldServingSecret(data map[string][]byte) caSecret {
	return caSecret{Metadata: ObjectMeta{Name: oldServingSecretName, Namespace: defaultAPINamespace}, Data: data}
}

func TestTheSecretThatMediaAPIMintedIsDeleted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := newCoreAPI()
		api.seed(t, "secrets/"+oldServingSecretName, oldServingSecret(map[string][]byte{
			"tls.crt": []byte("leaf"), "tls.key": []byte("key"), "ca.crt": []byte("ca"), "ca.key": []byte("ca key"),
		}))

		mustSucceed(t, deleteOldServingSecret(testAPIClient(t, api.handler()), defaultAPINamespace))

		mustMatchAll(t, api.wrote(), []string{"DELETE secrets/" + oldServingSecretName})
	})
}

// A Secret with no ca.key is a pair that the owner brought, and the
// owner deletes it.
func TestAnOwnersSecretIsKept(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := newCoreAPI()
		api.seed(t, "secrets/"+oldServingSecretName, oldServingSecret(map[string][]byte{
			"tls.crt": []byte("leaf"), "tls.key": []byte("key"),
		}))

		mustSucceed(t, deleteOldServingSecret(testAPIClient(t, api.handler()), defaultAPINamespace))

		mustMatch(t, len(api.wrote()), 0)
	})
}

func TestNoOldSecretIsNoWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := newCoreAPI()

		mustSucceed(t, deleteOldServingSecret(testAPIClient(t, api.handler()), defaultAPINamespace))

		mustMatch(t, len(api.wrote()), 0)
	})
}

// The ConfigMap media-api-ca follows the signer's CAs for the clients
// of the release before, and a round that changes no CA writes nothing.
func TestTheLegacyConfigMapFollowsTheSignersCAs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := newCoreAPI()
		publisher := &legacyCAPublisher{client: testAPIClient(t, api.handler()), namespace: defaultAPINamespace,
			report: func(string) {}}
		first := podcertificatestest.NewCA(t, podcertificates.ECDSAP384)
		second := podcertificatestest.NewCA(t, podcertificates.ECDSAP384)

		publisher.publish(first.Trusted)
		publisher.publish(first.Trusted)
		both := append(append(first.Trusted[:0:0], first.Trusted...), second.Trusted...)
		publisher.publish(both)

		mustMatchAll(t, api.wrote(), []string{"POST configmaps/media-api-ca", "PUT configmaps/media-api-ca"})
		written := &ConfigMap{}
		api.mustRead(t, "configmaps/"+legacyCAConfigMapName, written)
		mustMatch(t, written.Data[legacyCAKey], string(podcertificates.EncodeCertificates(both...)))
	})
}

// followLegacy runs the publisher's watch of the ConfigMap until the
// test ends.
func followLegacy(t *testing.T, api *coreAPI, publisher *legacyCAPublisher) {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	t.Cleanup(func() {
		stop()
		<-done
	})
	go func() {
		defer close(done)
		publisher.follow(ctx, testWatcher(t, api.handler()))
	}()
	synctest.Wait()
}

// A person or a program that deletes or edits the legacy ConfigMap does
// not wait for the next CA to see it restored.
func TestTheLegacyConfigMapIsRestored(t *testing.T) {
	edited := &ConfigMap{Metadata: ObjectMeta{Name: legacyCAConfigMapName, Namespace: defaultAPINamespace},
		Data: map[string]string{legacyCAKey: "not a CA"}}
	cases := []struct {
		name   string
		tamper func(t *testing.T, api *coreAPI)
	}{
		{"deleted", func(t *testing.T, api *coreAPI) { api.remove("configmaps/" + legacyCAConfigMapName) }},
		{"edited", func(t *testing.T, api *coreAPI) { api.seed(t, "configmaps/"+legacyCAConfigMapName, edited) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				api := newCoreAPI()
				publisher := &legacyCAPublisher{client: testAPIClient(t, api.handler()), namespace: defaultAPINamespace,
					report: func(string) {}}
				followLegacy(t, api, publisher)
				ca := podcertificatestest.NewCA(t, podcertificates.ECDSAP384)
				publisher.publish(ca.Trusted)

				c.tamper(t, api)
				synctest.Wait()

				written := &ConfigMap{}
				api.mustRead(t, "configmaps/"+legacyCAConfigMapName, written)
				mustMatch(t, written.Data[legacyCAKey], string(podcertificates.EncodeCertificates(ca.Trusted...)))
			})
		})
	}
}
