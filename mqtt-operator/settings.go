package main

// The operator's settings. The Deployment states them as environment
// variables, and the operator refuses to start with a value it cannot
// use, because a wrong value shows only later: the API server refuses a
// certificate under an hour, and a CA that expires before its
// certificates stops every client at once.

import (
	"fmt"
	"time"
)

// The variables the Deployment sets.
const (
	caKeyTypeVariable         = "CA_KEY_TYPE"
	caLifetimeVariable        = "CA_LIFETIME"
	leafLifetimeVariable      = "CERTIFICATE_LIFETIME"
	bundlePropagationVariable = "BUNDLE_PROPAGATION"
	mosquittoImageVariable    = "MOSQUITTO_IMAGE"
)

// The key types of the CA. Root plan 96 makes ML-DSA-87 the default only
// where every verifier checks it. Go's crypto/tls does not offer ML-DSA
// in its signature_algorithms, and OpenSSL refuses to present a chain
// that the client did not offer, so a Go client cannot connect to a
// broker whose certificate an ML-DSA CA signed. Go clients connect to
// these brokers, so the default is P-384.
const (
	caKeyECDSAP384 = "ECDSAP384"
	caKeyMLDSA87   = "ML-DSA-87"
)

// The limits of a certificate's lifetime. The API server refuses a
// request whose maxExpirationSeconds is under an hour or over 91 days.
const (
	minimumLeafLifetime = time.Hour
	maximumLeafLifetime = 91 * 24 * time.Hour
)

// settings are the values the operator read at start.
type settings struct {
	caKeyType         string
	caLifetime        time.Duration
	leafLifetime      time.Duration
	bundlePropagation time.Duration
	mosquittoImage    string
	// operatorImage is the image of the operator's own pod, which runs
	// the reloader in each broker's pod.
	operatorImage string
}

// defaultSettings are the values of a Deployment that sets none, except
// the images, which the Deployment and the operator's pod name.
func defaultSettings() settings {
	return settings{
		caKeyType:         caKeyECDSAP384,
		caLifetime:        2160 * time.Hour,
		leafLifetime:      168 * time.Hour,
		bundlePropagation: 10 * time.Minute,
	}
}

// readSettings reads each variable through lookup, and names the first
// variable whose value the operator cannot use.
func readSettings(lookup func(string) string) (settings, error) {
	s := defaultSettings()
	if value := lookup(caKeyTypeVariable); value != "" {
		if value != caKeyMLDSA87 && value != caKeyECDSAP384 {
			return s, fmt.Errorf("%s is %q; set it to %s or %s", caKeyTypeVariable, value, caKeyECDSAP384, caKeyMLDSA87)
		}
		s.caKeyType = value
	}
	s.mosquittoImage = lookup(mosquittoImageVariable)
	if s.mosquittoImage == "" {
		return s, fmt.Errorf("%s is not set; set it to the Mosquitto image that each broker runs", mosquittoImageVariable)
	}
	durations := []struct {
		variable string
		into     *time.Duration
	}{
		{caLifetimeVariable, &s.caLifetime},
		{leafLifetimeVariable, &s.leafLifetime},
		{bundlePropagationVariable, &s.bundlePropagation},
	}
	for _, setting := range durations {
		value := lookup(setting.variable)
		if value == "" {
			continue
		}
		parsed, err := time.ParseDuration(value)
		if err != nil || parsed <= 0 {
			return s, fmt.Errorf("%s is %q; set it to a positive duration such as 168h", setting.variable, value)
		}
		*setting.into = parsed
	}
	if s.leafLifetime < minimumLeafLifetime || s.leafLifetime > maximumLeafLifetime {
		return s, fmt.Errorf("%s is %s; the API server accepts from 1h to 2184h", leafLifetimeVariable, s.leafLifetime)
	}
	// The CA renews at two thirds of its lifetime, and its last
	// certificate has to expire before the CA does, so the CA has to
	// outlive several certificates.
	if s.caLifetime < 3*s.leafLifetime {
		return s, fmt.Errorf("%s is %s; it must be at least 3 times %s (%s)",
			caLifetimeVariable, s.caLifetime, leafLifetimeVariable, s.leafLifetime)
	}
	// The old CA signs until the propagation ends, and a certificate
	// ends no later than its CA. The old CA has a third of its lifetime
	// left when the rotation starts, and the API server refuses a
	// certificate shorter than an hour, so the propagation has to leave
	// the old CA at least that hour.
	if s.caLifetime/3-s.bundlePropagation < minimumLeafLifetime {
		return s, fmt.Errorf("%s is %s; it must end at least 1h before the old CA does, a third of %s (%s)",
			bundlePropagationVariable, s.bundlePropagation, caLifetimeVariable, s.caLifetime)
	}
	return s, nil
}
