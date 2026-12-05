//go:build !pod

package main

// The read of the gossip settings at start. The operator refuses to
// start with a value it cannot use, because a value that is wrong shows
// only later: the API server refuses a leaf under an hour, and a CA that
// expires before its leaves stops every store at once.
// kubernetes/podcertificates checks the CA's settings, and this file
// checks the settings that only the pods read. It is in the operator's
// build alone, because the pod build does not link the package.

import (
	"fmt"
	"slices"
	"strings"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

// readGossipSettings reads each variable through lookup, and names the
// first variable whose value the operator cannot use.
func readGossipSettings(lookup func(string) string) (gossipSettings, error) {
	s := defaultGossipSettings()
	signing, err := podcertificates.ReadSettings(lookup, podcertificates.Variables{
		CAKeyType:         gossipCAKeyTypeVariable,
		CALifetime:        gossipCALifetimeVariable,
		LeafLifetime:      gossipLeafLifetimeVariable,
		BundlePropagation: gossipBundlePropagationVariable,
	}, s.certificates())
	if err != nil {
		return s, err
	}
	s.caKeyType, s.caLifetime = signing.CAKeyType, signing.CALifetime
	s.leafLifetime, s.bundlePropagation = signing.LeafLifetime, signing.BundlePropagation
	if value := lookup(gossipLeafKeyTypeVariable); value != "" {
		if !slices.Contains(leafKeyTypes, value) {
			return s, fmt.Errorf("%s is %q; set it to one of %s", gossipLeafKeyTypeVariable, value, strings.Join(leafKeyTypes, ", "))
		}
		s.leafKeyType = value
	}
	if value := lookup(gossipKeyExchangeGroupsVariable); value != "" {
		s.keyExchangeGroups = value
	}
	return s, nil
}

// certificates are the settings of the CA and the leaves, in the
// package's terms.
func (s gossipSettings) certificates() podcertificates.Settings {
	return podcertificates.Settings{
		CAKeyType:         s.caKeyType,
		CALifetime:        s.caLifetime,
		LeafLifetime:      s.leafLifetime,
		BundlePropagation: s.bundlePropagation,
	}
}
