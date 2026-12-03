package main

// The operator's settings for gossip over mutual TLS (plan 104). The
// Deployment states them as environment variables, and the operator
// refuses to start with a value it cannot use, because a value that is
// wrong shows only later: the API server refuses a leaf under an hour,
// and a CA that expires before its leaves stops every store at once.

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// gossipMode is how one agent gossips. A namespace chooses Plaintext or
// MutualTLS, and Permissive is the mode of a durable copy during a
// switch, which accepts both.
type gossipMode string

const (
	gossipPlaintext  gossipMode = "Plaintext"
	gossipPermissive gossipMode = "Permissive"
	gossipMutualTLS  gossipMode = "MutualTLS"
)

// The variables the Deployment sets.
const (
	gossipDefaultModeVariable       = "GOSSIP_DEFAULT_MODE"
	gossipCAKeyTypeVariable         = "GOSSIP_CA_KEY_TYPE"
	gossipCALifetimeVariable        = "GOSSIP_CA_LIFETIME"
	gossipLeafKeyTypeVariable       = "GOSSIP_LEAF_KEY_TYPE"
	gossipLeafLifetimeVariable      = "GOSSIP_LEAF_LIFETIME"
	gossipKeyExchangeGroupsVariable = "GOSSIP_KEY_EXCHANGE_GROUPS"
	gossipBundlePropagationVariable = "GOSSIP_BUNDLE_PROPAGATION"
)

// The key types of a CA. ML-DSA-87 depends on lattices alone, and
// ECDSAP384 is the fallback for an API server or a peer that refuses it.
const (
	caKeyMLDSA87   = "ML-DSA-87"
	caKeyECDSAP384 = "ECDSAP384"
)

// The key types the kubelet makes for a podCertificate projection. The
// signer signs each of them, so the setting only chooses which one the
// kubelet makes.
var leafKeyTypes = []string{"ECDSAP256", "ECDSAP384", "ECDSAP521", "ED25519", "RSA3072", "RSA4096"}

// The limits of a leaf's lifetime. The API server refuses a request
// whose maxExpirationSeconds is under an hour or over 91 days.
const (
	minimumLeafLifetime = time.Hour
	maximumLeafLifetime = 91 * 24 * time.Hour
)

// gossipSettings are the values the operator read at start.
type gossipSettings struct {
	defaultMode       gossipMode
	caKeyType         string
	caLifetime        time.Duration
	leafKeyType       string
	leafLifetime      time.Duration
	keyExchangeGroups string
	bundlePropagation time.Duration
}

// defaultGossipSettings are the values of a Deployment that sets none.
func defaultGossipSettings() gossipSettings {
	return gossipSettings{
		defaultMode:       gossipMutualTLS,
		caKeyType:         caKeyMLDSA87,
		caLifetime:        2160 * time.Hour,
		leafKeyType:       "ECDSAP384",
		leafLifetime:      168 * time.Hour,
		keyExchangeGroups: "X25519MLKEM768,SECP256R1MLKEM768",
		bundlePropagation: 10 * time.Minute,
	}
}

// readGossipSettings reads each variable through lookup, and names the
// first variable whose value the operator cannot use.
func readGossipSettings(lookup func(string) string) (gossipSettings, error) {
	s := defaultGossipSettings()
	if value := lookup(gossipDefaultModeVariable); value != "" {
		mode := gossipMode(value)
		if mode != gossipMutualTLS && mode != gossipPlaintext {
			return s, fmt.Errorf("%s is %q; set it to MutualTLS or Plaintext", gossipDefaultModeVariable, value)
		}
		s.defaultMode = mode
	}
	if value := lookup(gossipCAKeyTypeVariable); value != "" {
		if value != caKeyMLDSA87 && value != caKeyECDSAP384 {
			return s, fmt.Errorf("%s is %q; set it to %s or %s", gossipCAKeyTypeVariable, value, caKeyMLDSA87, caKeyECDSAP384)
		}
		s.caKeyType = value
	}
	if value := lookup(gossipLeafKeyTypeVariable); value != "" {
		if !slices.Contains(leafKeyTypes, value) {
			return s, fmt.Errorf("%s is %q; set it to one of %s", gossipLeafKeyTypeVariable, value, strings.Join(leafKeyTypes, ", "))
		}
		s.leafKeyType = value
	}
	if value := lookup(gossipKeyExchangeGroupsVariable); value != "" {
		s.keyExchangeGroups = value
	}
	durations := []struct {
		variable string
		into     *time.Duration
	}{
		{gossipCALifetimeVariable, &s.caLifetime},
		{gossipLeafLifetimeVariable, &s.leafLifetime},
		{gossipBundlePropagationVariable, &s.bundlePropagation},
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
		return s, fmt.Errorf("%s is %s; the API server accepts from 1h to 2184h", gossipLeafLifetimeVariable, s.leafLifetime)
	}
	// The CA renews at two thirds of its lifetime, and its last leaf has
	// to expire before the CA does, so the CA has to outlive several
	// leaves.
	if s.caLifetime < 3*s.leafLifetime {
		return s, fmt.Errorf("%s is %s; it must be at least 3 times %s (%s)",
			gossipCALifetimeVariable, s.caLifetime, gossipLeafLifetimeVariable, s.leafLifetime)
	}
	return s, nil
}

// leafMaxExpirationSeconds is the value the operator writes into each
// projection, so a request never asks for less than the setting.
func (s gossipSettings) leafMaxExpirationSeconds() int32 {
	return int32(s.leafLifetime / time.Second)
}
