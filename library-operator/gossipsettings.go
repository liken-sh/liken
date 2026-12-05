package main

// The operator's settings for gossip over mutual TLS (plan 104). The
// Deployment states them as environment variables, and the operator
// reads them at start (gossipsettingsread.go). The pods that the
// operator builds take the leaf's key type, its lifetime, and the key
// exchange groups from them.

import (
	"time"
)

// The variables the Deployment sets.
const (
	gossipCAKeyTypeVariable         = "GOSSIP_CA_KEY_TYPE"
	gossipCALifetimeVariable        = "GOSSIP_CA_LIFETIME"
	gossipLeafKeyTypeVariable       = "GOSSIP_LEAF_KEY_TYPE"
	gossipLeafLifetimeVariable      = "GOSSIP_LEAF_LIFETIME"
	gossipKeyExchangeGroupsVariable = "GOSSIP_KEY_EXCHANGE_GROUPS"
	gossipBundlePropagationVariable = "GOSSIP_BUNDLE_PROPAGATION"
)

// The key types the kubelet makes for a podCertificate projection. The
// signer signs each of them, so the setting only chooses which one the
// kubelet makes.
var leafKeyTypes = []string{"ECDSAP256", "ECDSAP384", "ECDSAP521", "ED25519", "RSA3072", "RSA4096"}

// gossipSettings are the values the operator read at start.
type gossipSettings struct {
	caKeyType         string
	caLifetime        time.Duration
	leafKeyType       string
	leafLifetime      time.Duration
	keyExchangeGroups string
	bundlePropagation time.Duration
}

// defaultGossipSettings are the values of a Deployment that sets none.
// The CA's key type is podcertificates.MLDSA87, which depends on
// lattices alone. The pod build does not link that package, so the
// value is written here.
func defaultGossipSettings() gossipSettings {
	return gossipSettings{
		caKeyType:         "ML-DSA-87",
		caLifetime:        2160 * time.Hour,
		leafKeyType:       "ECDSAP384",
		leafLifetime:      168 * time.Hour,
		keyExchangeGroups: "X25519MLKEM768,SECP256R1MLKEM768",
		bundlePropagation: 10 * time.Minute,
	}
}

// leafMaxExpirationSeconds is the value the operator writes into each
// projection, so a request never asks for less than the setting.
func (s gossipSettings) leafMaxExpirationSeconds() int32 {
	return int32(s.leafLifetime / time.Second)
}
