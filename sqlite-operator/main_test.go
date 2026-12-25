package main

import (
	"strings"
	"testing"
)

func TestCheckSchema(t *testing.T) {
	const first = "CREATE TABLE plays (id TEXT NOT NULL PRIMARY KEY);"
	for _, tc := range []struct{ name, accepted, proposed, refusal string }{
		{"the first one", "", first, ""},
		{"another column", first, "CREATE TABLE plays (id TEXT NOT NULL PRIMARY KEY, note TEXT NOT NULL DEFAULT '');", ""},
		{"a table less", first, "CREATE TABLE films (id TEXT NOT NULL PRIMARY KEY);", "plays"},
		{"not SQL", "", "CREATE TABEL plays (id);", "syntax"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkSchema(t.Context(), tc.accepted, tc.proposed)
			equal(t, err != nil, tc.refusal != "")
			if err != nil && !strings.Contains(err.Error(), tc.refusal) {
				t.Errorf("the refusal is %q, want one with %q", err, tc.refusal)
			}
		})
	}
}

func TestCommandNamesWhatIsMissing(t *testing.T) {
	for _, name := range []string{"NODE_NAME", "POD_NAME", "POD_NAMESPACE"} {
		t.Setenv(name, "")
	}
	for args, want := range map[string]string{
		"operator": "POD_NAMESPACE", "agent": "NODE_NAME", "plugin": "NODE_NAME", "agent redy": "usage", "": "usage",
	} {
		err := command(t.Context(), strings.Fields(args))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q gives %v, want an error with %q", args, err, want)
		}
	}
}
