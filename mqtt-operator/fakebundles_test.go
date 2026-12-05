package main

// The fake API server's check of a ClusterTrustBundle. A client checks
// a server against the CAs that the bundle contains, so the API server
// refuses a bundle with anything else in it. The fake refuses the same
// bundles, so a test that publishes a bundle that a cluster would
// refuse sees the refusal.

import (
	"crypto/x509"
	"encoding/pem"
	"fmt"
)

// maxTrustBundleBytesOfTheAPIServer is MaxTrustBundleSize in
// k8s.io/kubernetes pkg/apis/certificates. The operator's own constant
// is not used here, so a wrong value there fails a test.
const maxTrustBundleBytesOfTheAPIServer = 1024 * 1024

// validateTrustBundle makes the checks of validateTrustBundle in
// k8s.io/kubernetes v1.37.2 pkg/apis/certificates/validation, with its
// messages: the bundle has at most 1 MiB and at least one certificate,
// each block is a CERTIFICATE with no headers, each certificate is a
// CA with valid basic constraints, and no certificate appears twice.
func validateTrustBundle(bundle string) error {
	if len(bundle) > maxTrustBundleBytesOfTheAPIServer {
		return fmt.Errorf("spec.trustBundle: Too long: may not be more than %d bytes", maxTrustBundleBytesOfTheAPIServer)
	}
	var faults []string
	indices := map[string][]int{}
	rest := []byte(bundle)
	for index := 0; ; index++ {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		switch {
		case block.Type != "CERTIFICATE":
			faults = append(faults, fmt.Sprintf("entry %d has bad block type: %v", index, block.Type))
		case len(block.Headers) != 0:
			faults = append(faults, fmt.Sprintf("entry %d has PEM block headers", index))
		case err != nil:
			faults = append(faults, fmt.Sprintf("entry %d does not parse as X.509", index))
		case !cert.IsCA:
			faults = append(faults, fmt.Sprintf("entry %d does not have the CA bit set", index))
		case !cert.BasicConstraintsValid:
			faults = append(faults, fmt.Sprintf("entry %d has invalid basic constraints", index))
		default:
			indices[string(block.Bytes)] = append(indices[string(block.Bytes)], index)
		}
	}
	// As the API server does, the fake reports a duplicate or a missing
	// certificate only in a bundle with no other fault.
	if len(faults) > 0 {
		return fmt.Errorf("spec.trustBundle: Invalid value: %q: %v", "<value omitted>", faults)
	}
	if len(indices) == 0 {
		faults = append(faults, "at least one trust anchor must be provided")
	}
	for _, found := range indices {
		if len(found) > 1 {
			faults = append(faults, fmt.Sprintf("duplicate trust anchor (indices %v)", found))
		}
	}
	if len(faults) > 0 {
		return fmt.Errorf("spec.trustBundle: Invalid value: %q: %v", "<value omitted>", faults)
	}
	return nil
}
