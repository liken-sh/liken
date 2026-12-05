package main

import (
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

// podCertificateIn returns the first podCertificate projection of the
// DaemonSet in the manifest file.
func podCertificateIn(t *testing.T, path string) *corev1.PodCertificateProjection {
	t.Helper()
	for _, volume := range daemonSetIn(t, path).Spec.Template.Spec.Volumes {
		if volume.Projected == nil {
			continue
		}
		for _, source := range volume.Projected.Sources {
			if source.PodCertificate != nil {
				return source.PodCertificate
			}
		}
	}
	t.Fatalf("the DaemonSet in %s has no podCertificate projection", path)
	return nil
}

// The API server sets an absent maxExpirationSeconds to 86400, so the
// capture pod's projection names the signer's leaf lifetime, and the
// two must match.
func TestTheCaptureProjectionAsksForTheSignersLeafLifetime(t *testing.T) {
	projection := podCertificateIn(t, "deploy/capture.yaml")
	want := podcertificates.DefaultSettings().MaxExpirationSeconds()
	if got := projection.MaxExpirationSeconds; got == nil || *got != want {
		t.Errorf("the projection asks for %v seconds, want %d, the signer's %s", got, want, time.Duration(want)*time.Second)
	}
	if projection.SignerName != apiSignerName || projection.KeyType != "ECDSAP384" {
		t.Errorf("the projection asks %s for a %s key, want %s and ECDSAP384", projection.SignerName, projection.KeyType, apiSignerName)
	}
}
