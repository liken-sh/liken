package main

import (
	"strings"
	"testing"
	"time"
)

func TestTheOperatorRefusesASettingItCannotUse(t *testing.T) {
	cases := []struct {
		name      string
		variables map[string]string
		want      string
	}{
		{"no Mosquitto image", map[string]string{}, mosquittoImageVariable},
		{"an unknown CA key type", map[string]string{caKeyTypeVariable: "RSA2048"}, caKeyTypeVariable},
		{"a lifetime that is not a duration", map[string]string{leafLifetimeVariable: "a week"}, leafLifetimeVariable},
		{"a certificate shorter than an hour", map[string]string{leafLifetimeVariable: "30m"}, leafLifetimeVariable},
		{"a CA that does not outlive three certificates", map[string]string{caLifetimeVariable: "200h"}, caLifetimeVariable},
		{"a propagation that leaves the old CA no hour", map[string]string{bundlePropagationVariable: "720h"}, bundlePropagationVariable},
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

func TestTheSettingsDefaultToAP384CAAndAWeekLongCertificate(t *testing.T) {
	s, err := readSettings(func(name string) string {
		return map[string]string{mosquittoImageVariable: mosquittoImage, caKeyTypeVariable: caKeyMLDSA87}[name]
	})
	if err != nil {
		t.Fatalf("readSettings: %v", err)
	}
	if s.caKeyType != caKeyMLDSA87 || s.leafLifetime != 168*time.Hour || s.caLifetime != 2160*time.Hour {
		t.Errorf("the settings are %+v, want ML-DSA-87 as set, a 168h certificate, and a 2160h CA", s)
	}
	if defaultSettings().caKeyType != caKeyECDSAP384 {
		t.Errorf("the default CA key type is %s, want %s", defaultSettings().caKeyType, caKeyECDSAP384)
	}
}
