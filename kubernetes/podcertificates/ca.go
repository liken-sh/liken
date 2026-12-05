package podcertificates

// The CA's life. The CA is in a Secret in the operator's namespace, and
// each CA certificate that a peer must trust is published as a
// ClusterTrustBundle, which the kubelet writes into each pod that
// projects the signer's bundles.
//
// A rotation has no gap. The operator publishes the new CA beside the
// old one, waits for the kubelets to write the new bundle into the pods,
// signs from the new CA, and removes the old CA when the last leaf it
// signed has expired. The kubelet gives no signal when it has written a
// pod's bundle, so the wait is a deadline. The deadline counts from the
// time the signer first reads the new CA in a published bundle, because
// the kubelets cannot write a bundle that the API server has not
// accepted yet. Each step and that time are annotations on the Secret,
// so a restart continues the rotation.

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"time"
)

// The key types of a CA, by the values of the setting CA_KEY_TYPE.
const (
	MLDSA87   = "ML-DSA-87"
	ECDSAP384 = "ECDSAP384"
)

// The keys of the CA's Secret. issuing is the CA that signs now, next is
// a new CA that is published and does not sign yet, and retired is the
// older CAs that stay trusted until their last leaf expires.
const (
	issuingCertKey  = "issuing.crt"
	issuingKeyKey   = "issuing.key"
	nextCertKey     = "next.crt"
	nextKeyKey      = "next.key"
	retiredCertsKey = "retired.crt"
)

// The suffixes of the annotations that record the CA's state, after the
// operator's prefix, such as mqtt.liken.sh/ca-step.
const (
	stepSuffix              = "step"
	publishedAtSuffix       = "published-at"
	bundleSeenAtSuffix      = "bundle-seen-at"
	retireAtSuffix          = "retire-at"
	compromiseMintedSuffix  = "compromise-minted"
	compromiseStartedSuffix = "compromise-started"
)

// The steps of a rotation.
const (
	StepSteady     = "Steady"
	StepPublishing = "Publishing"
	StepRetiring   = "Retiring"
)

// clockSkew is how far a peer's clock may be behind. A leaf's notBefore
// is this far in the past, and an old CA stays trusted this long after
// its last leaf expires.
const clockSkew = time.Minute

// CA is one CA certificate and its key. A retired CA has no key, because
// nothing signs with it again.
type CA struct {
	Certificate *x509.Certificate
	Key         crypto.Signer
}

// Serial is the CA's serial in lowercase hex, which names its
// ClusterTrustBundle.
func (c *CA) Serial() string { return c.Certificate.SerialNumber.Text(16) }

// MintCA makes a CA of the key type that lasts lifetime from now. The
// CA has no name constraints, because webpki, the verifier of the Rust
// programs, refuses every certificate under a URI name constraint.
func MintCA(keyType, subject string, lifetime time.Duration, now time.Time) (*CA, error) {
	key, err := generateKey(keyType)
	if err != nil {
		return nil, err
	}
	serial := randomSerial()
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: subject + " " + serial.Text(16)},
		NotBefore:             now.Add(-clockSkew),
		NotAfter:              now.Add(lifetime),
		IsCA:                  true,
		BasicConstraintsValid: true,
		MaxPathLenZero:        true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	cert, err := certify(template, template, key.Public(), key)
	if err != nil {
		return nil, err
	}
	return &CA{Certificate: cert, Key: key}, nil
}

func generateKey(keyType string) (crypto.Signer, error) {
	switch keyType {
	case MLDSA87:
		return mldsa.GenerateKey(mldsa.MLDSA87())
	case ECDSAP384:
		return ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	}
	return nil, fmt.Errorf("the CA key type %q is not %s or %s", keyType, MLDSA87, ECDSAP384)
}

// certify signs the template with the parent's key, and parses the
// result, so that the caller has the certificate's Raw bytes.
func certify(template, parent *x509.Certificate, publicKey any, key crypto.Signer) (*x509.Certificate, error) {
	der, err := x509.CreateCertificate(rand.Reader, template, parent, publicKey, key)
	if err != nil {
		return nil, err
	}
	return x509.ParseCertificate(der)
}

// randomSerial is a positive serial of 128 random bits, which RFC 5280
// allows up to 20 octets for. crypto/rand.Int does not fail since Go
// 1.24, because the system's random source cannot fail.
func randomSerial() *big.Int {
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	return serial
}

// keyTypeOf is the key type of a CA certificate, in the setting's terms.
func keyTypeOf(cert *x509.Certificate) string {
	if cert.PublicKeyAlgorithm == x509.ECDSA {
		return ECDSAP384
	}
	return MLDSA87
}

// caState is what the Secret records.
type caState struct {
	step        string
	issuing     *CA
	next        *CA
	retired     []*x509.Certificate
	publishedAt time.Time
	// bundleSeenAt is when the signer first read the next CA in a
	// published bundle. The propagation counts from it. A Secret that
	// an older signer wrote has none, and the signer then records the
	// time it reads the bundle.
	bundleSeenAt time.Time
	retireAt     time.Time
	// compromiseMinted is the serial of the CA minted for a compromise
	// that the operator has not finished handling.
	compromiseMinted string
	// compromiseStarted is when the operator started to handle that
	// compromise. Each pod created before it has a leaf from the
	// compromised CA.
	compromiseStarted time.Time
}

// trusted is every CA certificate the bundles publish.
func (s caState) trusted() []*x509.Certificate {
	var certs []*x509.Certificate
	if s.issuing != nil {
		certs = append(certs, s.issuing.Certificate)
	}
	if s.next != nil {
		certs = append(certs, s.next.Certificate)
	}
	return append(certs, s.retired...)
}

// decodeCAData reads the CAs from the Secret's data.
func decodeCAData(data map[string][]byte) (caState, error) {
	var state caState
	var err error
	if state.issuing, err = decodeCA(data[issuingCertKey], data[issuingKeyKey]); err != nil {
		return state, fmt.Errorf("the issuing CA: %w", err)
	}
	if state.next, err = decodeCA(data[nextCertKey], data[nextKeyKey]); err != nil {
		return state, fmt.Errorf("the next CA: %w", err)
	}
	if state.retired, err = decodeCerts(data[retiredCertsKey]); err != nil {
		return state, fmt.Errorf("the retired CAs: %w", err)
	}
	return state, nil
}

// decodeCAState reads the state from the Secret's data and from the
// annotations that start with prefix. A Secret with no issuing CA and no
// next CA is a state with nothing in it, which the operator fills. The
// step must match the CAs, because each step reads a CA that it needs:
// Steady and Retiring sign from the issuing CA and have no next CA, and
// Publishing has a next CA. A person who edits the Secret by hand can
// break that, and the signer then writes nothing until the person
// corrects it.
func decodeCAState(data map[string][]byte, annotations map[string]string, prefix string) (caState, error) {
	state, err := decodeCAData(data)
	if err != nil {
		return state, err
	}
	state.step = annotations[prefix+stepSuffix]
	state.compromiseMinted = annotations[prefix+compromiseMintedSuffix]
	if state.step == "" {
		state.step = StepSteady
	}
	for _, at := range []struct {
		suffix string
		into   *time.Time
	}{{publishedAtSuffix, &state.publishedAt}, {bundleSeenAtSuffix, &state.bundleSeenAt}, {retireAtSuffix, &state.retireAt}, {compromiseStartedSuffix, &state.compromiseStarted}} {
		if text := annotations[prefix+at.suffix]; text != "" {
			if *at.into, err = time.Parse(time.RFC3339, text); err != nil {
				return state, fmt.Errorf("the annotation %s: %w", prefix+at.suffix, err)
			}
		}
	}
	empty := state.issuing == nil && state.next == nil
	matches := map[string]bool{
		StepSteady:     empty || state.issuing != nil && state.next == nil,
		StepPublishing: state.next != nil,
		StepRetiring:   state.issuing != nil && state.next == nil,
	}
	if !matches[state.step] {
		return state, fmt.Errorf("the annotation %s is %q, and the Secret has an issuing CA: %v, and a next CA: %v; want Steady or Retiring with an issuing CA alone, or Publishing with a next CA",
			prefix+stepSuffix, state.step, state.issuing != nil, state.next != nil)
	}
	return state, nil
}

// decodeCA reads one CA from its certificate and its key, and answers
// nil when the Secret has neither.
func decodeCA(certPEM, keyPEM []byte) (*CA, error) {
	if len(certPEM) == 0 && len(keyPEM) == 0 {
		return nil, nil
	}
	certs, err := decodeCerts(certPEM)
	if err != nil {
		return nil, err
	}
	if len(certs) != 1 {
		return nil, fmt.Errorf("the certificate has %d blocks, want 1", len(certs))
	}
	block, _ := pem.Decode(keyPEM)
	if block == nil {
		return nil, errors.New("the key is not PEM")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	key, signs := parsed.(crypto.Signer)
	if !signs {
		return nil, errors.New("the key cannot sign")
	}
	return &CA{Certificate: certs[0], Key: key}, nil
}

// decodeCerts reads every CERTIFICATE block.
func decodeCerts(text []byte) ([]*x509.Certificate, error) {
	var certs []*x509.Certificate
	for {
		var block *pem.Block
		block, text = pem.Decode(text)
		if block == nil {
			return certs, nil
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, err
		}
		certs = append(certs, cert)
	}
}

// encode writes the state into the Secret's data and annotations. It
// keeps every annotation the state does not own, so the compromise
// annotation that a person set stays until the operator has handled it.
func (s caState) encode(annotations map[string]string, prefix string) (map[string][]byte, map[string]string) {
	data := map[string][]byte{}
	for _, pair := range []struct {
		ca        *CA
		cert, key string
	}{{s.issuing, issuingCertKey, issuingKeyKey}, {s.next, nextCertKey, nextKeyKey}} {
		if pair.ca == nil {
			continue
		}
		// MarshalPKCS8PrivateKey encodes every key type that MintCA makes
		// and that decodeCA reads.
		key, _ := x509.MarshalPKCS8PrivateKey(pair.ca.Key)
		data[pair.cert] = EncodeCertificates(pair.ca.Certificate)
		data[pair.key] = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key})
	}
	if len(s.retired) > 0 {
		data[retiredCertsKey] = EncodeCertificates(s.retired...)
	}
	written := map[string]string{}
	for key, value := range annotations {
		written[key] = value
	}
	written[prefix+stepSuffix] = s.step
	setOrDrop(written, prefix+publishedAtSuffix, s.publishedAt)
	setOrDrop(written, prefix+bundleSeenAtSuffix, s.bundleSeenAt)
	setOrDrop(written, prefix+retireAtSuffix, s.retireAt)
	setOrDrop(written, prefix+compromiseStartedSuffix, s.compromiseStarted)
	if s.compromiseMinted != "" {
		written[prefix+compromiseMintedSuffix] = s.compromiseMinted
	} else {
		delete(written, prefix+compromiseMintedSuffix)
	}
	return data, written
}

func setOrDrop(annotations map[string]string, key string, at time.Time) {
	if at.IsZero() {
		delete(annotations, key)
		return
	}
	annotations[key] = at.UTC().Format(time.RFC3339)
}

// EncodeCertificates writes each certificate as a PEM block.
func EncodeCertificates(certs ...*x509.Certificate) []byte {
	var out bytes.Buffer
	for _, cert := range certs {
		_ = pem.Encode(&out, &pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})
	}
	return out.Bytes()
}

// caEvent is one Event the CA posts on its Secret, by the reason with no
// prefix.
type caEvent struct {
	reason  string
	message string
}

// The reasons of the CA's Events, after the operator's prefix.
const (
	reasonCAMinted            = "CAMinted"
	reasonCARotationStarted   = "CARotationStarted"
	reasonCAIssuingFromNew    = "CAIssuingFromNew"
	reasonCARetired           = "CARetired"
	reasonCACompromiseHandled = "CACompromiseHandled"
)

// advanceCA takes the state one step, and answers the new state, the
// Event of the step, and whether the state changed. A step that records
// a time and changes no step posts no Event. published is the CA
// certificates the bundles contain, which a Secret that a person deleted
// leaves behind. The caller writes the Secret before it acts on the new
// state, so a restart reads the step it was in.
func advanceCA(state caState, settings Settings, subject string, published []*x509.Certificate, now time.Time) (caState, *caEvent, bool, error) {
	first := state.issuing == nil && state.next == nil && len(published) == 0
	deleted := state.issuing == nil && state.next == nil && len(published) > 0
	renew := state.step == StepSteady && state.issuing != nil && renewDue(state.issuing.Certificate, settings, now)
	var minted *CA
	if first || deleted || renew {
		var err error
		if minted, err = MintCA(settings.CAKeyType, subject, settings.CALifetime, now); err != nil {
			return state, nil, false, err
		}
	}
	switch {
	case first:
		return caState{step: StepSteady, issuing: minted}, &caEvent{reasonCAMinted,
			fmt.Sprintf("Minted the %s CA %s", settings.CAKeyType, minted.Serial())}, true, nil
	case deleted:
		// The Secret was deleted, and the bundles still trust the CAs it
		// had. Their leaves stay valid until they expire, so they stay in
		// the bundles as retired CAs, and the new CA waits for the bundles
		// like any rotation.
		return caState{step: StepPublishing, next: minted, retired: published, publishedAt: now},
			&caEvent{reasonCARotationStarted, fmt.Sprintf("The Secret was deleted. Published the new %s CA %s, and wait %s for the bundles to reach the pods",
				settings.CAKeyType, minted.Serial(), settings.BundlePropagation)}, true, nil
	case renew:
		state.step, state.next, state.publishedAt = StepPublishing, minted, now
		return state, &caEvent{reasonCARotationStarted, fmt.Sprintf("Published the new %s CA %s beside %s, and wait %s for the bundles to reach the pods",
			settings.CAKeyType, minted.Serial(), state.issuing.Serial(), settings.BundlePropagation)}, true, nil
	case state.step == StepPublishing && state.bundleSeenAt.IsZero() && inBundles(state.next, published):
		state.bundleSeenAt = now
		return state, nil, true, nil
	case state.step == StepPublishing && !state.bundleSeenAt.IsZero() && !now.Before(state.bundleSeenAt.Add(settings.BundlePropagation)):
		if state.issuing != nil {
			state.retired = append(state.retired, state.issuing.Certificate)
		}
		state.issuing, state.next = state.next, nil
		state.step, state.publishedAt, state.bundleSeenAt = StepRetiring, time.Time{}, time.Time{}
		state.retireAt = now.Add(settings.LeafLifetime + clockSkew)
		return state, &caEvent{reasonCAIssuingFromNew, fmt.Sprintf("Signing from the CA %s. The old CAs leave the bundles at %s",
			state.issuing.Serial(), state.retireAt.UTC().Format(time.RFC3339))}, true, nil
	case state.step == StepRetiring && !now.Before(state.retireAt):
		state.retired, state.retireAt, state.step = nil, time.Time{}, StepSteady
		return state, &caEvent{reasonCARetired, "Removed the old CAs from the bundles, because their last leaves have expired"}, true, nil
	}
	return state, nil, false, nil
}

// inBundles reports whether a published bundle contains the CA.
func inBundles(ca *CA, bundles []*x509.Certificate) bool {
	return slices.ContainsFunc(bundles, func(cert *x509.Certificate) bool { return cert.Equal(ca.Certificate) })
}

// renewDue reports whether the CA is at two thirds of its lifetime, or
// of another key type than the setting, which is how a person starts a
// rotation to another algorithm.
func renewDue(cert *x509.Certificate, settings Settings, now time.Time) bool {
	return keyTypeOf(cert) != settings.CAKeyType || !now.Before(renewAt(cert))
}

// renewAt is two thirds of the way through the CA's lifetime.
func renewAt(cert *x509.Certificate) time.Time {
	return cert.NotBefore.Add(cert.NotAfter.Sub(cert.NotBefore) * 2 / 3)
}

// nextCAWake is the next time the state changes on its own.
func nextCAWake(state caState, settings Settings) time.Time {
	switch state.step {
	case StepPublishing:
		// Until the bundle is published, the watch of the bundles wakes
		// the signer, and no time is due.
		if state.bundleSeenAt.IsZero() {
			return time.Time{}
		}
		return state.bundleSeenAt.Add(settings.BundlePropagation)
	case StepRetiring:
		return state.retireAt
	}
	return renewAt(state.issuing.Certificate)
}

// replaceAfterCompromise replaces every CA with a new one. A state whose
// issuing CA is the one minted for the compromise is already replaced,
// so a restart in the middle of the procedure continues it.
func replaceAfterCompromise(state caState, settings Settings, subject string, now time.Time) (caState, bool, error) {
	if state.compromiseMinted != "" && state.issuing != nil && state.issuing.Serial() == state.compromiseMinted {
		return state, false, nil
	}
	issuing, err := MintCA(settings.CAKeyType, subject, settings.CALifetime, now)
	if err != nil {
		return state, false, err
	}
	return caState{step: StepSteady, issuing: issuing, compromiseMinted: issuing.Serial()}, true, nil
}
