package main

import (
	"io"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/apiservertest"
	"github.com/liken-sh/liken/kubernetes/events"
	"github.com/liken-sh/liken/kubernetes/events/eventstest"
	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
)

// signerOver is the media signer with a client of the control plane,
// whose SubjectAccessReviews answer plane.allowed.
func signerOver(t *testing.T, plane *controlPlane) (*mediaSigner, *eventstest.Events) {
	t.Helper()
	recorded := &eventstest.Events{}
	client := apiclient.New(apiservertest.Host, apiservertest.Start(t, recorded.Around(plane.handler())).Client(), "")
	recorder := events.New(t.Context(), client, apiComponent, events.Options{Instance: "media-api-test", Log: io.Discard})
	return &mediaSigner{client: client, recorder: recorder, namespace: defaultAPINamespace}, recorded
}

// decideFor answers the signer's decision for a pod of the
// ServiceAccount in the namespace.
func decideFor(t *testing.T, signer *mediaSigner, namespace, serviceAccount string) podcertificates.Decision {
	t.Helper()
	pod := podcertificatestest.Pod(namespace, "pod-1", serviceAccount, mediaSignerName)
	return signer.decide(t.Context(), podcertificatestest.Request(pod, mediaSignerName), pod)
}

// media-api signs its own leaf in memory, so a pod of its
// ServiceAccount that asks the signer is refused, even with a grant.
func TestMediaAPIsOwnPodIsRefusedALeaf(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		plane := newControlPlane()
		signer, _ := signerOver(t, plane)

		decision := decideFor(t, signer, defaultAPINamespace, apiServiceAccount)

		want := podcertificates.Deny(denySignedInMemory, "media-api signs its own leaf in memory, so the ServiceAccount "+
			defaultAPINamespace+"/"+apiServiceAccount+" gets no leaf of the signer "+mediaSignerName+
			"; remove its podCertificate projection")
		mustMatch(t, reflect.DeepEqual(decision, want), true)
		mustMatch(t, len(plane.reviews), 0)
	})
}

func TestAPermittedPodGetsAClientLeaf(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		signer, _ := signerOver(t, newControlPlane())

		decision := decideFor(t, signer, "studio", "recorder")

		want := podcertificates.ServiceAccountLeaf(mediaSignerDomain, "studio", "recorder")
		mustMatch(t, reflect.DeepEqual(decision, podcertificates.Issue(want)), true)
	})
}

func TestAPodThatMayNotUseTheSignerIsDenied(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		plane := newControlPlane()
		plane.allowed = false
		signer, _ := signerOver(t, plane)

		decision := decideFor(t, signer, "studio", "recorder")

		want := podcertificates.Deny(denyNotPermitted,
			"The ServiceAccount studio/recorder may not use the signer media.liken.sh/api. Bind it to the ClusterRole media-api-client")
		mustMatch(t, reflect.DeepEqual(decision, want), true)
	})
}

// A review that the API server did not answer is a retry, not a
// denial, because a denial is final.
func TestAnUnansweredReviewIsARetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		signer, _ := signerOver(t, newControlPlane())
		signer.client = apiclient.New(apiservertest.Host, downServer(t).Client(), "")

		decision := decideFor(t, signer, "studio", "recorder")

		// Decision has no accessor, so the test reads its retry field.
		mustMatch(t, reflect.ValueOf(decision).FieldByName("retry").IsNil(), false)
	})
}

func TestACompromiseTellsTheOwnerToRestartTheClientPods(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		signer, recorded := signerOver(t, newControlPlane())
		secret := events.ObjectReference{APIVersion: "v1", Kind: "Secret", Namespace: defaultAPINamespace, Name: mediaCASecretName}

		sentence, err := signer.compromised(t.Context(), secret, time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC))
		mustSucceed(t, err)
		synctest.Wait()

		mustMatch(t, sentence, "media-api signed its own leaf from the new CA")
		posted := recorded.About("Secret", mediaCASecretName)
		mustMatch(t, len(posted), 1)
		mustMatch(t, posted[0].Reason, reasonCACompromiseRestartPods)
		mustMatch(t, posted[0].Type, "Warning")
		mustMatch(t, strings.Contains(posted[0].Message, "2026-12-05T09:00:00Z"), true)
	})
}

// Each signer of liken names its CA after the signer.
func TestTheCAIsNamedForTheSigner(t *testing.T) {
	config := (&mediaSigner{namespace: defaultAPINamespace}).config(podcertificates.DefaultSettings(), io.Discard, podcertificates.Reports{})

	mustMatch(t, config.CASubject, "media.liken.sh/api CA")
}
