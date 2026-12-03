//go:build !pod

package main

// The CA that signs each agent's gossip certificate (plan 104). The CA
// is in the Secret library-gossip-ca in the operator's namespace, and its
// certificate is published as a ClusterTrustBundle, which the kubelet
// writes into each pod with an agent.
//
// A rotation has no gap. The operator publishes the new CA beside the
// old one, waits for the kubelets to write the new bundle into the pods,
// signs from the new CA, and removes the old CA when the last leaf it
// signed has expired. The kubelet gives no signal when it has written a
// pod's bundle, so the wait is a deadline. The operator records each step
// as an annotation on the Secret, so a restart continues the rotation.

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
	"time"
)

// The Secret and the keys it contains. issuing is the CA that signs now,
// next is a new CA that is published and does not sign yet, and retired
// is the older CAs that stay trusted until their last leaf expires.
const (
	gossipCASecret     = "library-gossip-ca"
	caIssuingCertKey   = "issuing.crt"
	caIssuingKeyKey    = "issuing.key"
	caNextCertKey      = "next.crt"
	caNextKeyKey       = "next.key"
	caRetiredCertsKey  = "retired.crt"
	caStepAnnotation   = "library.liken.sh/gossip-ca-step"
	caPublishedAtAnnot = "library.liken.sh/gossip-ca-published-at"
	caRetireAtAnnot    = "library.liken.sh/gossip-ca-retire-at"
	// A person sets this annotation when the CA's key is compromised.
	caCompromisedAnnotation = "library.liken.sh/compromised"
	// The serial of the CA the operator minted for a compromise, so a
	// restart in the middle of the procedure does not mint again.
	caCompromiseMintedAnnot = "library.liken.sh/gossip-ca-compromise-minted"
	// When the operator started to handle a compromise. Each pod created
	// before it has a certificate from the compromised CA and is deleted,
	// and each pod created after it has a certificate from the new CA, so
	// a run that continues the procedure deletes only the pods that are
	// left from before.
	caCompromiseStartedAnnot = "library.liken.sh/gossip-ca-compromise-started"
)

// The Events the CA posts on its Secret.
const (
	reasonCAMinted            = "GossipCAMinted"
	reasonCARotationStarted   = "GossipCARotationStarted"
	reasonCAIssuingFromNew    = "GossipCAIssuingFromNew"
	reasonCARetired           = "GossipCARetired"
	reasonCACompromiseHandled = "GossipCACompromiseHandled"
)

// clockSkew is how far a peer's clock may be behind. A leaf's notBefore
// is this far in the past, and an old CA stays trusted this long after
// its last leaf expires.
const clockSkew = time.Minute

// caPair is one CA: its certificate, and its key where the operator has
// it. A retired CA has no key, because nothing signs with it again.
type caPair struct {
	cert *x509.Certificate
	key  crypto.Signer
}

// serial is the CA's serial in lowercase hex, which names its
// ClusterTrustBundle.
func (p *caPair) serial() string { return p.cert.SerialNumber.Text(16) }

// caState is what the Secret records.
type caState struct {
	step        string
	issuing     *caPair
	next        *caPair
	retired     []*x509.Certificate
	publishedAt time.Time
	retireAt    time.Time
	// compromiseMinted is the serial of the CA minted for a compromise
	// that the operator has not finished handling.
	compromiseMinted string
	// compromiseStarted is when the operator started to handle that
	// compromise.
	compromiseStarted time.Time
}

// trusted is every CA certificate the bundles publish.
func (s caState) trusted() []*x509.Certificate {
	var certs []*x509.Certificate
	if s.issuing != nil {
		certs = append(certs, s.issuing.cert)
	}
	if s.next != nil {
		certs = append(certs, s.next.cert)
	}
	return append(certs, s.retired...)
}

// mintCA makes a CA of the key type. The CA has no name constraints,
// because webpki refuses every certificate under a URI name constraint.
func mintCA(keyType string, lifetime time.Duration, now time.Time) (*caPair, error) {
	var key crypto.Signer
	var err error
	switch keyType {
	case caKeyMLDSA87:
		key, err = mldsa.GenerateKey(mldsa.MLDSA87())
	case caKeyECDSAP384:
		key, err = ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	default:
		err = fmt.Errorf("the CA key type %q is not one the operator mints", keyType)
	}
	if err != nil {
		return nil, err
	}
	serial, err := randomSerial()
	if err != nil {
		return nil, err
	}
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "library.liken.sh gossip CA " + serial.Text(16)},
		NotBefore:             now.Add(-clockSkew),
		NotAfter:              now.Add(lifetime),
		IsCA:                  true,
		BasicConstraintsValid: true,
		MaxPathLenZero:        true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	return &caPair{cert: cert, key: key}, nil
}

// randomSerial is a positive serial of 128 random bits, which RFC 5280
// allows up to 20 octets for.
func randomSerial() (*big.Int, error) {
	return rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
}

// caKeyType is the key type of a CA certificate, in the setting's terms.
func caKeyType(cert *x509.Certificate) string {
	if cert.PublicKeyAlgorithm == x509.ECDSA {
		return caKeyECDSAP384
	}
	return caKeyMLDSA87
}

// decodeCAState reads the state from the Secret's data and annotations.
// A Secret with no issuing CA and no next CA is a state with nothing in
// it, which the operator fills.
func decodeCAState(data map[string][]byte, annotations map[string]string) (caState, error) {
	state := caState{step: annotations[caStepAnnotation], compromiseMinted: annotations[caCompromiseMintedAnnot]}
	if state.step == "" {
		state.step = caSteady
	}
	var err error
	if state.issuing, err = decodePair(data[caIssuingCertKey], data[caIssuingKeyKey]); err != nil {
		return state, fmt.Errorf("the issuing CA: %w", err)
	}
	if state.next, err = decodePair(data[caNextCertKey], data[caNextKeyKey]); err != nil {
		return state, fmt.Errorf("the next CA: %w", err)
	}
	if state.retired, err = decodeCerts(data[caRetiredCertsKey]); err != nil {
		return state, fmt.Errorf("the retired CAs: %w", err)
	}
	for _, at := range []struct {
		annotation string
		into       *time.Time
	}{{caPublishedAtAnnot, &state.publishedAt}, {caRetireAtAnnot, &state.retireAt},
		{caCompromiseStartedAnnot, &state.compromiseStarted}} {
		if text := annotations[at.annotation]; text != "" {
			if *at.into, err = time.Parse(time.RFC3339, text); err != nil {
				return state, fmt.Errorf("the annotation %s: %w", at.annotation, err)
			}
		}
	}
	return state, nil
}

// decodePair reads one CA from its certificate and its key, and answers
// nil when the Secret has neither.
func decodePair(certPEM, keyPEM []byte) (*caPair, error) {
	if len(certPEM) == 0 && len(keyPEM) == 0 {
		return nil, nil
	}
	certs, err := decodeCerts(certPEM)
	if err != nil {
		return nil, err
	}
	if len(certs) != 1 {
		return nil, fmt.Errorf("the certificate has %d blocks, not 1", len(certs))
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
	return &caPair{cert: certs[0], key: key}, nil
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
// annotation a person set stays until the operator has handled it.
func (s caState) encode(annotations map[string]string) (map[string][]byte, map[string]string, error) {
	data := map[string][]byte{}
	for _, pair := range []struct {
		ca        *caPair
		cert, key string
	}{{s.issuing, caIssuingCertKey, caIssuingKeyKey}, {s.next, caNextCertKey, caNextKeyKey}} {
		if pair.ca == nil {
			continue
		}
		key, err := x509.MarshalPKCS8PrivateKey(pair.ca.key)
		if err != nil {
			return nil, nil, err
		}
		data[pair.cert] = encodeCerts([]*x509.Certificate{pair.ca.cert})
		data[pair.key] = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key})
	}
	if len(s.retired) > 0 {
		data[caRetiredCertsKey] = encodeCerts(s.retired)
	}
	written := map[string]string{}
	for key, value := range annotations {
		written[key] = value
	}
	written[caStepAnnotation] = s.step
	setOrDrop(written, caPublishedAtAnnot, s.publishedAt)
	setOrDrop(written, caRetireAtAnnot, s.retireAt)
	setOrDrop(written, caCompromiseStartedAnnot, s.compromiseStarted)
	if s.compromiseMinted != "" {
		written[caCompromiseMintedAnnot] = s.compromiseMinted
	} else {
		delete(written, caCompromiseMintedAnnot)
	}
	return data, written, nil
}

func setOrDrop(annotations map[string]string, key string, at time.Time) {
	if at.IsZero() {
		delete(annotations, key)
		return
	}
	annotations[key] = at.UTC().Format(time.RFC3339)
}

func encodeCerts(certs []*x509.Certificate) []byte {
	var out bytes.Buffer
	for _, cert := range certs {
		_ = pem.Encode(&out, &pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})
	}
	return out.Bytes()
}

// caEvent is one Event the CA posts on its Secret.
type caEvent struct {
	reason  string
	message string
	warning bool
}

// advanceCA takes the state one step, and answers the new state, the
// Events of the step, and whether the state changed. published is the
// CA certificates the bundles hold, which a Secret that a person deleted
// leaves behind. The caller writes the Secret before it acts on the new
// state, so a restart reads the step it was in.
func advanceCA(state caState, settings gossipSettings, published []*x509.Certificate, now time.Time) (caState, []caEvent, bool, error) {
	mint := func() (*caPair, error) { return mintCA(settings.caKeyType, settings.caLifetime, now) }
	switch {
	case state.issuing == nil && state.next == nil && len(published) == 0:
		issuing, err := mint()
		if err != nil {
			return state, nil, false, err
		}
		return caState{step: caSteady, issuing: issuing}, []caEvent{{reasonCAMinted,
			fmt.Sprintf("minted the %s gossip CA %s", settings.caKeyType, issuing.serial()), false}}, true, nil
	case state.issuing == nil && state.next == nil:
		// The Secret was deleted, and the bundles still trust the CAs it
		// had. Their leaves stay valid until they expire, so they stay in
		// the bundle as retired CAs, and the new CA waits for the bundle
		// like any rotation.
		next, err := mint()
		if err != nil {
			return state, nil, false, err
		}
		return caState{step: caPublishing, next: next, retired: published, publishedAt: now},
			[]caEvent{{reasonCARotationStarted, fmt.Sprintf("the Secret was deleted; published the new CA %s and wait %s for the bundles to reach the pods",
				next.serial(), settings.bundlePropagation), false}}, true, nil
	case state.step == caSteady && state.issuing != nil && renewDue(state.issuing.cert, settings, now):
		next, err := mint()
		if err != nil {
			return state, nil, false, err
		}
		state.step, state.next, state.publishedAt = caPublishing, next, now
		return state, []caEvent{{reasonCARotationStarted, fmt.Sprintf("published the new %s CA %s beside %s, and wait %s for the bundles to reach the pods",
			settings.caKeyType, next.serial(), state.issuing.serial(), settings.bundlePropagation), false}}, true, nil
	case state.step == caPublishing && state.next != nil && !now.Before(state.publishedAt.Add(settings.bundlePropagation)):
		if state.issuing != nil {
			state.retired = append(state.retired, state.issuing.cert)
		}
		state.issuing, state.next = state.next, nil
		state.step, state.publishedAt = caRetiring, time.Time{}
		state.retireAt = now.Add(settings.leafLifetime + clockSkew)
		return state, []caEvent{{reasonCAIssuingFromNew, fmt.Sprintf("signing from the CA %s; the old CAs leave the bundles at %s",
			state.issuing.serial(), state.retireAt.UTC().Format(time.RFC3339)), false}}, true, nil
	case state.step == caRetiring && !now.Before(state.retireAt):
		state.retired, state.retireAt, state.step = nil, time.Time{}, caSteady
		return state, []caEvent{{reasonCARetired, "removed the old CAs from the bundles, because their last leaves have expired", false}}, true, nil
	}
	return state, nil, false, nil
}

// renewDue reports whether the CA is at two thirds of its lifetime, or
// of another key type than the setting, which is how a person starts a
// rotation to a new algorithm.
func renewDue(cert *x509.Certificate, settings gossipSettings, now time.Time) bool {
	if caKeyType(cert) != settings.caKeyType {
		return true
	}
	return !now.Before(renewAt(cert))
}

// renewAt is two thirds of the way through the CA's lifetime.
func renewAt(cert *x509.Certificate) time.Time {
	return cert.NotBefore.Add(cert.NotAfter.Sub(cert.NotBefore) * 2 / 3)
}

// nextCAWake is the next time the state changes on its own, or zero.
func nextCAWake(state caState, settings gossipSettings) time.Time {
	switch state.step {
	case caPublishing:
		return state.publishedAt.Add(settings.bundlePropagation)
	case caRetiring:
		return state.retireAt
	}
	if state.issuing != nil {
		return renewAt(state.issuing.cert)
	}
	return time.Time{}
}

// handleCompromise replaces every CA with a new one. The caller then
// deletes every member pod and removes the annotation. A state whose
// issuing CA is the one minted for the compromise is already replaced,
// so a restart in the middle of the procedure continues it.
func handleCompromise(state caState, settings gossipSettings, now time.Time) (caState, bool, error) {
	if state.compromiseMinted != "" && state.issuing != nil && state.issuing.serial() == state.compromiseMinted {
		return state, false, nil
	}
	issuing, err := mintCA(settings.caKeyType, settings.caLifetime, now)
	if err != nil {
		return state, false, err
	}
	return caState{step: caSteady, issuing: issuing, compromiseMinted: issuing.serial()}, true, nil
}
