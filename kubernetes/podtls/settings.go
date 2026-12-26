// Package podtls builds the TLS configuration of a Go program that
// serves or connects with a certificate that the kubelet wrote into its
// pod, from a podCertificate projection and a clusterTrustBundle
// projection.
//
// The kubelet replaces the credential bundle before the leaf ends, and
// replaces the trust bundle when a CA of the signer changes. So
// CredentialFile and TrustFiles read their files again at each
// handshake, and a program always presents its current leaf and trusts
// the current CAs, with no timer and no watch.
//
// A program reads its Settings with ReadSettings, from the variables
// TLS_MIN_VERSION and TLS_KEY_EXCHANGE_GROUPS. The defaults accept TLS
// 1.3 and the hybrid post-quantum groups only, as root plan 96 asks. A
// server wraps its listener with Listen, which calls an Observer after
// each handshake, so that the program counts the negotiated groups in
// its own metrics:
//
//	settings, err := podtls.ReadSettings(os.Getenv)
//	config := settings.ServerConfig(podtls.CredentialFile(credentials),
//		podtls.TrustFiles(trust), tls.RequireAndVerifyClientCert)
//	listener := podtls.Listen(inner, config, podtls.Observer{Handshake: count})
//
// The package links no k8s.io package, so a small program such as a
// capture server can use it.
package podtls

import (
	"crypto/tls"
	"fmt"
	"slices"
	"strings"
)

// The variables that ReadSettings reads.
const (
	MinVersionVariable        = "TLS_MIN_VERSION"
	KeyExchangeGroupsVariable = "TLS_KEY_EXCHANGE_GROUPS"
)

// Settings are the TLS versions and key exchange groups that a server
// accepts and a client offers.
type Settings struct {
	// MinVersion is tls.VersionTLS13 or tls.VersionTLS12.
	MinVersion uint16
	// Groups are the key exchange groups, in the order of preference.
	Groups []tls.CurveID
}

// groups are the key exchange groups that the settings accept, by
// their names in the IANA TLS Supported Groups registry. A name is
// compared without case, so the values that library-operator accepts
// for GOSSIP_KEY_EXCHANGE_GROUPS are valid here too.
var groups = []namedGroup{
	{"X25519MLKEM768", tls.X25519MLKEM768, true},
	{"SecP256r1MLKEM768", tls.SecP256r1MLKEM768, true},
	{"SecP384r1MLKEM1024", tls.SecP384r1MLKEM1024, true},
	{"x25519", tls.X25519, false},
	{"secp256r1", tls.CurveP256, false},
	{"secp384r1", tls.CurveP384, false},
	{"secp521r1", tls.CurveP521, false},
}

type namedGroup struct {
	name   string
	id     tls.CurveID
	hybrid bool
}

// DefaultSettings accept TLS 1.3 and the hybrid groups only. A client
// with no ML-KEM fails its handshake, and the owner adds a classical
// group to the settings for such a client.
func DefaultSettings() Settings {
	return Settings{
		MinVersion: tls.VersionTLS13,
		Groups:     []tls.CurveID{tls.X25519MLKEM768, tls.SecP256r1MLKEM768, tls.SecP384r1MLKEM1024},
	}
}

// ReadSettings reads the settings through lookup, such as os.Getenv. An
// empty variable keeps its default. It refuses TLS 1.2 with no classical
// group, because the hybrid groups exist only in TLS 1.3, so no TLS 1.2
// handshake could complete.
func ReadSettings(lookup func(string) string) (Settings, error) {
	settings := DefaultSettings()
	switch value := lookup(MinVersionVariable); value {
	case "", "1.3":
	case "1.2":
		settings.MinVersion = tls.VersionTLS12
	default:
		return settings, fmt.Errorf("%s is %q; set it to 1.3 or 1.2", MinVersionVariable, value)
	}
	if value := lookup(KeyExchangeGroupsVariable); value != "" {
		settings.Groups = nil
		for name := range strings.SplitSeq(value, ",") {
			id, found := GroupID(strings.TrimSpace(name))
			if !found {
				return settings, fmt.Errorf("%s names the group %q; set it to a list of %s",
					KeyExchangeGroupsVariable, name, strings.Join(groupNames(), ", "))
			}
			settings.Groups = append(settings.Groups, id)
		}
	}
	if settings.MinVersion == tls.VersionTLS12 && !slices.ContainsFunc(settings.Groups, classical) {
		return settings, fmt.Errorf("%s is 1.2 and %s names only hybrid groups, which TLS 1.2 does not have; add a classical group such as x25519",
			MinVersionVariable, KeyExchangeGroupsVariable)
	}
	return settings, nil
}

// GroupID answers the group of an IANA name, compared without case.
func GroupID(name string) (tls.CurveID, bool) {
	for _, group := range groups {
		if strings.EqualFold(group.name, name) {
			return group.id, true
		}
	}
	return 0, false
}

// GroupName answers the IANA name of a group, which a metric's label
// carries. A group that the settings cannot name, such as the zero
// value of a handshake that negotiated none, answers its number.
func GroupName(id tls.CurveID) string {
	for _, group := range groups {
		if group.id == id {
			return group.name
		}
	}
	return fmt.Sprintf("%d", uint16(id))
}

func groupNames() []string {
	names := make([]string, 0, len(groups))
	for _, group := range groups {
		names = append(names, group.name)
	}
	return names
}

// classical reports whether a group exists in TLS 1.2. The settings
// hold only groups of the registry above.
func classical(id tls.CurveID) bool {
	return !slices.ContainsFunc(groups, func(group namedGroup) bool { return group.id == id && group.hybrid })
}
