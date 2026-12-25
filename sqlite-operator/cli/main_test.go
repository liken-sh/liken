package main

import (
	"bytes"
	"strings"
	"testing"
)

// alone runs the plugin where it needs no cluster.
func alone(t *testing.T, args ...string) (stdout, stderr string, err error) {
	var out, said bytes.Buffer
	err = plugin{stdin: strings.NewReader(""), stdout: &out, stderr: &said, connect: connect}.run(t.Context(), args)
	return out.String(), said.String(), err
}

func TestRunPrintsTheVersion(t *testing.T) {
	out, _, err := alone(t, "--version")
	check(t, err)
	if out != version+"\n" {
		t.Errorf("the version is %q", out)
	}
}

func TestTheHelp(t *testing.T) {
	for _, args := range [][]string{nil, {"--help"}, {"query", "-h"}} {
		out, said, err := alone(t, args...)
		check(t, err)
		if !strings.Contains(said, usageText) || out != "" {
			t.Errorf("%v prints %q, and %q on the standard output", args, said, out)
		}
		for _, flag := range completionFlags {
			if !strings.Contains(said, flag.name) {
				t.Errorf("completion offers %s, which is no flag", flag.name)
			}
		}
		if flags := strings.Count(said[strings.Index(said, "\nFlags:"):], "--"); flags < len(completionFlags)-3 {
			t.Errorf("the help has %d flags, and completion offers %d", flags, len(completionFlags))
		}
	}
}

func TestArgumentsThatMakeNoSense(t *testing.T) {
	for _, tc := range []struct{ args, want string }{
		{"restore", `unknown verb "restore", want query, backup, lost, or completion`},
		{"query --nope", "unknown flag"},
		{"query", "no Database named, as in: query progress"},
		{"backup", "no Database named"},
		{"query progress SELECT 1", "put it in quotes"},
		{"backup progress second", `backup takes one Database, and got "second" too`},
		{"backup progress -o json", "backup has no flag --output"},
		{"query progress -f x", "query has no flag --file"},
		{"lost progress --catch-up", "lost has no flag --catch-up"},
		{"query progress -o yaml", `unknown output format "yaml" for query, want table or json or csv`},
		{"lost progress -o csv", `unknown output format "csv" for lost, want table or json`},
		{"query progress --kubeconfig /missing/config", "/missing/config"},
		{"completion zsh", "zsh"},
	} {
		t.Run(tc.args, func(t *testing.T) {
			_, _, err := alone(t, strings.Fields(tc.args)...)
			failsWith(t, err, tc.want)
		})
	}
}
