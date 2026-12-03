package main

import (
	"strings"
	"testing"
	"time"
)

func TestTheGossipSettingsTakeTheirDefaults(t *testing.T) {
	got, err := readGossipSettings(func(string) string { return "" })
	if err != nil || got != defaultGossipSettings() {
		t.Errorf("settings = %+v, %v; want the defaults", got, err)
	}
}

func TestTheGossipSettingsReadEachVariable(t *testing.T) {
	values := map[string]string{
		gossipDefaultModeVariable:       "Plaintext",
		gossipCAKeyTypeVariable:         "ECDSAP384",
		gossipCALifetimeVariable:        "720h",
		gossipLeafKeyTypeVariable:       "ED25519",
		gossipLeafLifetimeVariable:      "24h",
		gossipKeyExchangeGroupsVariable: "X25519MLKEM768",
		gossipBundlePropagationVariable: "5m",
	}
	got, err := readGossipSettings(func(name string) string { return values[name] })
	want := gossipSettings{defaultMode: gossipPlaintext, caKeyType: caKeyECDSAP384, caLifetime: 720 * time.Hour,
		leafKeyType: "ED25519", leafLifetime: 24 * time.Hour, keyExchangeGroups: "X25519MLKEM768",
		bundlePropagation: 5 * time.Minute}
	if err != nil || got != want {
		t.Errorf("settings = %+v, %v; want %+v", got, err, want)
	}
}

func TestTheOperatorRefusesAGossipSettingItCannotUse(t *testing.T) {
	tests := []struct {
		variable, value string
	}{
		{gossipDefaultModeVariable, "Permissive"},
		{gossipCAKeyTypeVariable, "RSA4096"},
		{gossipLeafKeyTypeVariable, "ML-DSA-87"},
		{gossipLeafLifetimeVariable, "30m"},
		{gossipLeafLifetimeVariable, "2200h"},
		{gossipLeafLifetimeVariable, "a week"},
		{gossipCALifetimeVariable, "300h"},
		{gossipBundlePropagationVariable, "-1m"},
	}
	for _, test := range tests {
		t.Run(test.variable+"="+test.value, func(t *testing.T) {
			_, err := readGossipSettings(func(name string) string {
				if name == test.variable {
					return test.value
				}
				return ""
			})
			if err == nil || !strings.Contains(err.Error(), test.variable) {
				t.Errorf("error = %v, want one that names %s", err, test.variable)
			}
		})
	}
}
