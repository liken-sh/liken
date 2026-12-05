package podtls_test

import (
	"crypto/tls"
	"slices"
	"strings"
	"testing"

	"github.com/liken-sh/liken/kubernetes/podtls"
)

func TestReadSettingsReadsTheVersionAndTheGroups(t *testing.T) {
	cases := []struct {
		name       string
		version    string
		groups     string
		wantMin    uint16
		wantGroups []tls.CurveID
	}{
		{"no variable", "", "", tls.VersionTLS13,
			[]tls.CurveID{tls.X25519MLKEM768, tls.SecP256r1MLKEM768, tls.SecP384r1MLKEM1024}},
		{"TLS 1.2 with a classical group", "1.2", "X25519MLKEM768,x25519", tls.VersionTLS12,
			[]tls.CurveID{tls.X25519MLKEM768, tls.X25519}},
		{"names in library-operator's case", "1.3", "X25519MLKEM768, SECP256R1MLKEM768", tls.VersionTLS13,
			[]tls.CurveID{tls.X25519MLKEM768, tls.SecP256r1MLKEM768}},
		{"every classical curve", "1.3", "secp256r1,secp384r1,secp521r1", tls.VersionTLS13,
			[]tls.CurveID{tls.CurveP256, tls.CurveP384, tls.CurveP521}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := podtls.ReadSettings(variables(c.version, c.groups))
			if err != nil {
				t.Fatalf("ReadSettings: %v", err)
			}
			if got.MinVersion != c.wantMin || !slices.Equal(got.Groups, c.wantGroups) {
				t.Errorf("ReadSettings = %x %v, want %x %v", got.MinVersion, got.Groups, c.wantMin, c.wantGroups)
			}
		})
	}
}

func TestReadSettingsRefusesAValueThatNoHandshakeCanUse(t *testing.T) {
	cases := []struct {
		name, version, groups, want string
	}{
		{"TLS 1.1", "1.1", "", "TLS_MIN_VERSION is \"1.1\""},
		{"an unknown group", "", "X25519MLKEM768,ffdhe2048", "names the group \"ffdhe2048\""},
		{"TLS 1.2 with hybrid groups only", "1.2", "", "names only hybrid groups"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := podtls.ReadSettings(variables(c.version, c.groups))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("ReadSettings answered %v, want an error that contains %q", err, c.want)
			}
		})
	}
}

func variables(version, groups string) func(string) string {
	return func(name string) string {
		return map[string]string{podtls.MinVersionVariable: version, podtls.KeyExchangeGroupsVariable: groups}[name]
	}
}

func TestGroupNameIsTheIANANameOrTheNumber(t *testing.T) {
	cases := []struct {
		id   tls.CurveID
		want string
	}{
		{tls.X25519MLKEM768, "X25519MLKEM768"},
		{tls.CurveP384, "secp384r1"},
		{tls.MLKEM1024, "514"},
	}
	for _, c := range cases {
		if got := podtls.GroupName(c.id); got != c.want {
			t.Errorf("GroupName(%d) = %q, want %q", c.id, got, c.want)
		}
	}
}
