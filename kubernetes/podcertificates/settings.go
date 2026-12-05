package podcertificates

import (
	"fmt"
	"time"
)

// Settings are the CA's key type and the lifetimes of the CA and the
// leaves.
type Settings struct {
	// CAKeyType is MLDSA87 or ECDSAP384. A change starts a rotation.
	CAKeyType string
	// CALifetime is how long a CA lasts. The signer renews it at two
	// thirds of this time.
	CALifetime time.Duration
	// LeafLifetime is the longest leaf that the signer issues. A request
	// with a shorter maxExpirationSeconds gets a shorter leaf.
	LeafLifetime time.Duration
	// BundlePropagation is how long the signer waits after it publishes a
	// new CA before it signs from it, so that the kubelets have written
	// the new bundle into the pods.
	BundlePropagation time.Duration
}

// The limits of a leaf's lifetime. The API server refuses a request
// whose maxExpirationSeconds is under an hour or over 91 days.
const (
	MinimumLeafLifetime = time.Hour
	MaximumLeafLifetime = 91 * 24 * time.Hour
)

// Variables are the names of the environment variables that ReadSettings
// reads, so that each operator keeps the names it has.
type Variables struct {
	CAKeyType, CALifetime, LeafLifetime, BundlePropagation string
}

// DefaultVariables are the names that mqtt-operator uses.
var DefaultVariables = Variables{
	CAKeyType:         "CA_KEY_TYPE",
	CALifetime:        "CA_LIFETIME",
	LeafLifetime:      "CERTIFICATE_LIFETIME",
	BundlePropagation: "BUNDLE_PROPAGATION",
}

// DefaultSettings sign from an ML-DSA-87 CA that lasts 90 days, and
// issue leaves of 7 days.
//
// A leaf from an ML-DSA CA cannot authenticate a client that uses
// OpenSSL when the server is a Go program. Go 1.27 leaves ML-DSA out of
// the signature_algorithms_cert list of a CertificateRequest, to work
// around non-compliant middleboxes, and RFC 8446 section 4.4.2.3
// requires the client to send only a chain whose signatures the server
// listed, so OpenSSL sends no certificate. Go 1.28 is expected to drop
// the extension. See https://go.dev/issue/82536. An operator whose
// clients use OpenSSL sets ECDSAP384.
func DefaultSettings() Settings {
	return Settings{
		CAKeyType:         MLDSA87,
		CALifetime:        2160 * time.Hour,
		LeafLifetime:      168 * time.Hour,
		BundlePropagation: 10 * time.Minute,
	}
}

// ReadSettings reads each variable through lookup, such as os.Getenv,
// over the defaults, and names the first variable whose value the signer
// cannot use. An operator refuses to start with such a value, because a
// wrong value shows only later: the API server refuses a leaf under an
// hour, and a CA that expires before its leaves stops every peer at
// once.
func ReadSettings(lookup func(string) string, names Variables, defaults Settings) (Settings, error) {
	s := defaults
	if value := lookup(names.CAKeyType); value != "" {
		if value != MLDSA87 && value != ECDSAP384 {
			return s, fmt.Errorf("%s is %q; set it to %s or %s", names.CAKeyType, value, MLDSA87, ECDSAP384)
		}
		s.CAKeyType = value
	}
	for _, setting := range []struct {
		variable string
		into     *time.Duration
	}{
		{names.CALifetime, &s.CALifetime},
		{names.LeafLifetime, &s.LeafLifetime},
		{names.BundlePropagation, &s.BundlePropagation},
	} {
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
	if s.LeafLifetime < MinimumLeafLifetime || s.LeafLifetime > MaximumLeafLifetime {
		return s, fmt.Errorf("%s is %s; the API server accepts from 1h to 2184h", names.LeafLifetime, s.LeafLifetime)
	}
	// The CA renews at two thirds of its lifetime, and its last leaf has
	// to expire before the CA does, so the CA has to outlive several
	// leaves.
	if s.CALifetime < 3*s.LeafLifetime {
		return s, fmt.Errorf("%s is %s; it must be at least 3 times %s (%s)",
			names.CALifetime, s.CALifetime, names.LeafLifetime, s.LeafLifetime)
	}
	return s, nil
}

// MaxExpirationSeconds is the value that each podCertificate projection
// of the signer sets, so that a request asks for the whole lifetime of
// the setting. The API server sets an absent value to 86400.
func (s Settings) MaxExpirationSeconds() int32 {
	return int32(s.LeafLifetime / time.Second)
}
