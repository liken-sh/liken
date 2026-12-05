package main

import (
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
)

func TestTheOperatorRefusesASettingItCannotUse(t *testing.T) {
	cases := []struct {
		name      string
		variables map[string]string
		want      string
	}{
		{"no Mosquitto image", map[string]string{}, mosquittoImageVariable},
		{"an unknown CA key type", map[string]string{"CA_KEY_TYPE": "RSA2048"}, "CA_KEY_TYPE"},
		{"a lifetime that is not a duration", map[string]string{"CERTIFICATE_LIFETIME": "a week"}, "CERTIFICATE_LIFETIME"},
		{"a certificate shorter than an hour", map[string]string{"CERTIFICATE_LIFETIME": "30m"}, "CERTIFICATE_LIFETIME"},
		{"a CA that does not outlive three certificates", map[string]string{"CA_LIFETIME": "200h"}, "CA_LIFETIME"},
		{"a propagation that leaves the old CA no hour", map[string]string{"BUNDLE_PROPAGATION": "720h"}, "BUNDLE_PROPAGATION"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.name != "no Mosquitto image" {
				c.variables[mosquittoImageVariable] = mosquittoImage
			}
			_, err := readSettings(func(name string) string { return c.variables[name] })
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("readSettings answered %v, want an error that names %s", err, c.want)
			}
		})
	}
}

// Mosquitto's OpenSSL does not present a chain whose signature
// algorithm the client did not offer, and Go's crypto/tls does not
// offer ML-DSA, so the CA of this signer is P-384 unless the owner sets
// CA_KEY_TYPE.
func TestTheSettingsDefaultToAP384CAAndAWeekLongCertificate(t *testing.T) {
	cases := []struct {
		name      string
		variables map[string]string
		keyType   string
	}{
		{"no setting", map[string]string{}, podcertificates.ECDSAP384},
		{"CA_KEY_TYPE set to ML-DSA-87", map[string]string{"CA_KEY_TYPE": podcertificates.MLDSA87}, podcertificates.MLDSA87},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.variables[mosquittoImageVariable] = mosquittoImage
			s, err := readSettings(func(name string) string { return c.variables[name] })
			if err != nil {
				t.Fatalf("readSettings: %v", err)
			}
			got := s.certificates
			if got.CAKeyType != c.keyType || got.LeafLifetime != 168*time.Hour || got.CALifetime != 2160*time.Hour {
				t.Errorf("the settings are %+v, want %s, a 168h certificate, and a 2160h CA", got, c.keyType)
			}
		})
	}
}
