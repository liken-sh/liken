package podcertificates

// The CA's Secret and the signer's ClusterTrustBundles. The signer reads
// the Secret from the API server at each round, not from a watch,
// because it writes the Secret in the same round and acts on what it
// wrote, and a round runs only when something woke it.

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	authorizationv1 "k8s.io/api/authorization/v1"
	certificatesv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/kubernetes/events"
)

const bundlesPath = "/apis/certificates.k8s.io/v1/clustertrustbundles"

func secretPath(namespace, name string) string {
	return "/api/v1/namespaces/" + namespace + "/secrets/" + name
}

// ReadAuthority reads the CA from its Secret, for a replica that is not
// the leader and signs its own leaf in memory. leafLifetime is the
// signer's setting, which caps each leaf that the authority signs. It
// answers ErrNoCA until the leader has a CA that signs.
func ReadAuthority(ctx context.Context, client *apiclient.Client, namespace, secretName string, leafLifetime time.Duration) (*Authority, error) {
	secret, err := apiclient.Get[corev1.Secret](client.WithContext(ctx), secretPath(namespace, secretName))
	if errors.Is(err, apiclient.ErrNotFound) {
		return nil, ErrNoCA
	}
	if err != nil {
		return nil, err
	}
	return AuthorityFromSecret(secret, leafLifetime)
}

// AuthorityFromSecret reads the CA from a copy of its Secret, such as
// one from the operator's watch cache, as ReadAuthority does. It
// answers ErrNoCA when the Secret has no CA that signs yet.
func AuthorityFromSecret(secret *corev1.Secret, leafLifetime time.Duration) (*Authority, error) {
	state, err := decodeCAData(secret.Data)
	if err != nil {
		return nil, fmt.Errorf("reading the CA from the Secret %s/%s: %w", secret.Namespace, secret.Name, err)
	}
	if state.issuing == nil {
		return nil, ErrNoCA
	}
	return &Authority{Issuing: state.issuing, Trusted: state.trusted(), LeafLifetime: leafLifetime}, nil
}

// reconcileCA reads the Secret, takes the CA one step on, writes the
// Secret, and makes the bundles match. It answers the state, whether the
// signer may sign from it, and whether a step failed and must be tried
// again after CARetryWait.
func (s *Signer) reconcileCA(ctx context.Context, now time.Time) (caState, bool, bool) {
	c := s.config
	secret, err := apiclient.Get[corev1.Secret](c.Client.WithContext(ctx), secretPath(c.Namespace, c.SecretName))
	exists := err == nil
	if err != nil && !errors.Is(err, apiclient.ErrNotFound) {
		s.passes.Failed(fmt.Errorf("reading the CA: %w", err))
		return caState{}, false, true
	}
	if !exists {
		secret = &corev1.Secret{}
	}
	state, err := decodeCAState(secret.Data, secret.Annotations, c.AnnotationPrefix)
	if err != nil {
		// A person has to correct the Secret, and its change wakes the
		// signer, so no retry would help.
		s.passes.Failed(fmt.Errorf("the Secret %s/%s does not contain a CA that the signer can read: %w", c.Namespace, c.SecretName, err))
		return caState{}, false, false
	}
	if _, compromised := secret.Annotations[c.CompromiseAnnotation]; compromised && c.CompromiseAnnotation != "" {
		return s.handleCompromise(ctx, secret, state, now)
	}
	// Each step can make the next one due at once, such as a deleted
	// Secret whose propagation is zero, so a round takes up to three
	// steps.
	for range 3 {
		next, event, changed, err := advanceCA(state, c.Settings, c.CASubject, s.publishedCAs(), now)
		if err != nil {
			s.passes.Failed(fmt.Errorf("minting a CA: %w", err))
			return state, false, true
		}
		if !changed {
			break
		}
		if secret, err = s.writeCA(ctx, secret, next, exists, false); err != nil {
			s.passes.Failed(fmt.Errorf("writing the CA: %w", err))
			return state, false, true
		}
		exists = true
		state = next
		if event != nil {
			s.postCAEvent(secret, *event, false)
		}
	}
	retry := false
	if err := s.syncBundles(ctx, state, c.Sources.Bundles()); err != nil {
		s.passes.Failed(fmt.Errorf("publishing the CA bundles: %w", err))
		retry = true
	}
	s.remember(state)
	return state, true, retry
}

// handleCompromise runs the compromise procedure: a new CA, bundles
// that contain it alone, the operator's Compromised function, and then
// the annotation removed. The signer signs from the new CA as soon as
// the Secret records it, so a pod that starts again gets its leaf while
// the procedure continues. Each step can run again, so a restart
// continues the procedure.
func (s *Signer) handleCompromise(ctx context.Context, secret *corev1.Secret, state caState, now time.Time) (caState, bool, bool) {
	c := s.config
	fresh, changed, err := replaceAfterCompromise(state, c.Settings, c.CASubject, now)
	if err != nil {
		s.passes.Failed(fmt.Errorf("minting a CA after a compromise: %w", err))
		return state, false, true
	}
	if changed {
		if secret, err = s.writeCA(ctx, secret, fresh, true, false); err != nil {
			s.passes.Failed(fmt.Errorf("writing the CA after a compromise: %w", err))
			return state, false, true
		}
	}
	s.remember(fresh)
	// The old CAs must leave every bundle at once, and the watch can lack
	// a bundle that the signer created a moment ago, so the procedure
	// lists the bundles from the API server.
	bundles, err := s.servedBundles(ctx)
	if err == nil {
		err = s.syncBundles(ctx, fresh, bundles)
	}
	if err != nil {
		s.passes.Failed(fmt.Errorf("publishing the CA bundles after a compromise: %w", err))
		return fresh, true, true
	}
	// The start is recorded only once the bundles no longer contain the
	// old CA, so a pod created after it projects the new CA alone.
	if fresh.compromiseStarted.IsZero() {
		fresh.compromiseStarted = now.Truncate(time.Second)
		if secret, err = s.writeCA(ctx, secret, fresh, true, false); err != nil {
			s.passes.Failed(fmt.Errorf("recording the start of the compromise procedure: %w", err))
			return fresh, true, true
		}
	}
	message := "Replaced every CA with the CA " + fresh.issuing.Serial()
	if c.Compromised != nil {
		done, err := c.Compromised(ctx, s.secretReference(secret), fresh.compromiseStarted)
		if err != nil {
			s.passes.Failed(fmt.Errorf("acting on the compromise: %w", err))
			return fresh, true, true
		}
		if done != "" {
			message += ". " + done
		}
	}
	done := fresh
	done.compromiseMinted, done.compromiseStarted = "", time.Time{}
	if secret, err = s.writeCA(ctx, secret, done, true, true); err != nil {
		s.passes.Failed(fmt.Errorf("removing the compromise annotation: %w", err))
		return fresh, true, true
	}
	s.postCAEvent(secret, caEvent{reasonCACompromiseHandled, message}, true)
	s.remember(done)
	return done, true, false
}

// remember keeps the state for Authority and reports it.
func (s *Signer) remember(state caState) {
	if state.issuing == nil {
		return
	}
	s.mutex.Lock()
	s.authority = &Authority{Issuing: state.issuing, Trusted: state.trusted(), LeafLifetime: s.config.Settings.LeafLifetime}
	s.mutex.Unlock()
	if s.config.Reports.CA != nil {
		s.config.Reports.CA(state.issuing, state.step)
	}
}

// publishedCAs is the CA certificates the bundles contain now.
func (s *Signer) publishedCAs() []*x509.Certificate {
	var certs []*x509.Certificate
	for _, bundle := range s.config.Sources.Bundles() {
		if bundle.Spec.SignerName != s.config.SignerName {
			continue
		}
		parsed, err := decodeCerts([]byte(bundle.Spec.TrustBundle))
		if err == nil {
			certs = append(certs, parsed...)
		}
	}
	return certs
}

// writeCA writes the state into the Secret, and creates the Secret when
// it does not exist. dropCompromise removes the compromise annotation.
func (s *Signer) writeCA(ctx context.Context, secret *corev1.Secret, state caState, exists, dropCompromise bool) (*corev1.Secret, error) {
	c := s.config
	data, annotations := state.encode(secret.Annotations, c.AnnotationPrefix)
	if dropCompromise {
		delete(annotations, c.CompromiseAnnotation)
	}
	written := secret.DeepCopy()
	written.APIVersion, written.Kind = "v1", "Secret"
	written.Name, written.Namespace = c.SecretName, c.Namespace
	written.Type = corev1.SecretTypeOpaque
	written.Data, written.Annotations = data, annotations
	// A Secret has no value that JSON cannot encode.
	body, _ := json.Marshal(written)
	answer := &corev1.Secret{}
	method, path := http.MethodPut, secretPath(c.Namespace, c.SecretName)
	if !exists {
		method, path = http.MethodPost, "/api/v1/namespaces/"+c.Namespace+"/secrets"
	}
	if err := c.Client.WithContext(ctx).RequestJSON(method, path, body, answer); err != nil {
		return nil, err
	}
	return answer, nil
}

func (s *Signer) secretReference(secret *corev1.Secret) events.ObjectReference {
	return events.ObjectReference{APIVersion: "v1", Kind: "Secret", Namespace: s.config.Namespace,
		Name: s.config.SecretName, UID: string(secret.UID)}
}

// postCAEvent posts one Event on the Secret.
func (s *Signer) postCAEvent(secret *corev1.Secret, event caEvent, warning bool) {
	reason := s.config.CAReasonPrefix + event.reason
	if warning {
		s.config.Recorder.Warning(s.secretReference(secret), reason, event.message)
		return
	}
	s.config.Recorder.Normal(s.secretReference(secret), reason, event.message)
}

// BundleName names the ClusterTrustBundle of one CA. The API server
// requires a bundle with a signer name to be named with that signer
// name, with ':' in place of '/', and a suffix.
func BundleName(signerName, serial string) string {
	return strings.ReplaceAll(signerName, "/", ":") + ":" + serial
}

// syncBundles creates a bundle for each trusted CA, and deletes each
// bundle of the signer that names no trusted CA.
func (s *Signer) syncBundles(ctx context.Context, state caState, bundles []certificatesv1.ClusterTrustBundle) error {
	c := s.config
	wanted := map[string]string{}
	for _, cert := range state.trusted() {
		wanted[BundleName(c.SignerName, cert.SerialNumber.Text(16))] = string(EncodeCertificates(cert))
	}
	held := map[string]bool{}
	var failures []error
	for _, bundle := range bundles {
		if bundle.Spec.SignerName != c.SignerName {
			continue
		}
		held[bundle.Name] = true
		if _, keep := wanted[bundle.Name]; keep {
			continue
		}
		err := c.Client.WithContext(ctx).RequestJSON(http.MethodDelete, bundlesPath+"/"+url.PathEscape(bundle.Name), nil, nil)
		if err != nil && !errors.Is(err, apiclient.ErrNotFound) {
			failures = append(failures, err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(wanted)) {
		if held[name] {
			continue
		}
		bundle := certificatesv1.ClusterTrustBundle{
			TypeMeta: metav1.TypeMeta{APIVersion: "certificates.k8s.io/v1", Kind: "ClusterTrustBundle"},
			ObjectMeta: metav1.ObjectMeta{Name: name,
				Labels: map[string]string{c.BundleLabel: c.BundleLabelValue}},
			Spec: certificatesv1.ClusterTrustBundleSpec{SignerName: c.SignerName, TrustBundle: wanted[name]},
		}
		body, _ := json.Marshal(bundle)
		err := c.Client.WithContext(ctx).RequestJSON(http.MethodPost, bundlesPath, body, nil)
		if err != nil && !errors.Is(err, apiclient.ErrConflict) {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// servedBundles lists the signer's bundles from the API server.
func (s *Signer) servedBundles(ctx context.Context) ([]certificatesv1.ClusterTrustBundle, error) {
	var list certificatesv1.ClusterTrustBundleList
	err := s.config.Client.WithContext(ctx).RequestJSON(http.MethodGet,
		bundlesPath+"?fieldSelector="+url.QueryEscape("spec.signerName="+s.config.SignerName), nil, &list)
	return list.Items, err
}

// MayUse asks the API server, with a SubjectAccessReview, whether the
// ServiceAccount may use the signer in its namespace: the verb use on
// the resource signers of certificates.k8s.io, with the signer's name.
// The review names the namespace, so a RoleBinding there counts as well
// as a ClusterRoleBinding. The operator needs create on
// subjectaccessreviews, which system:auth-delegator grants.
func MayUse(ctx context.Context, client *apiclient.Client, signerName, namespace, serviceAccount string) (bool, error) {
	review := authorizationv1.SubjectAccessReview{
		TypeMeta: metav1.TypeMeta{APIVersion: "authorization.k8s.io/v1", Kind: "SubjectAccessReview"},
		Spec: authorizationv1.SubjectAccessReviewSpec{
			User:   ServiceAccountUser(namespace, serviceAccount),
			Groups: ServiceAccountGroups(namespace),
			ResourceAttributes: &authorizationv1.ResourceAttributes{
				Namespace: namespace, Group: "certificates.k8s.io", Resource: "signers",
				Verb: "use", Name: signerName,
			},
		},
	}
	body, _ := json.Marshal(review)
	var answer authorizationv1.SubjectAccessReview
	if err := client.WithContext(ctx).RequestJSON(http.MethodPost,
		"/apis/authorization.k8s.io/v1/subjectaccessreviews", body, &answer); err != nil {
		return false, err
	}
	return answer.Status.Allowed && !answer.Status.Denied, nil
}

func (s *Signer) logf(format string, values ...any) {
	fmt.Fprintf(s.log, "%s: the signer %s: %s\n", s.config.Component, s.config.SignerName, fmt.Sprintf(format, values...))
}
