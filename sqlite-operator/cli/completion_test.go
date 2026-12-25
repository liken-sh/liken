package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"k8s.io/client-go/dynamic"

	"github.com/liken-sh/liken/kubernetes/apiservertest"
)

func TestCompleteArgs(t *testing.T) {
	names := func(parse completionParse, nodes bool) []string {
		if parse.namespace != "" && parse.namespace != "example" || parse.context != "" && parse.context != "lab" {
			return []string{"the wrong namespace or context"}
		}
		if nodes {
			return []string{"node-1", "node-2"}
		}
		return []string{"progress", "settings"}
	}
	for _, tc := range []struct {
		args string // the word after the last space is the one to complete
		want []string
		then int
	}{
		{"", completionVerbs, compDirectiveNoFileComp},
		{"b", []string{"backup"}, compDirectiveNoFileComp},
		{"x", nil, compDirectiveNoFileComp},
		{"query ", []string{"progress", "settings"}, compDirectiveNoFileComp},
		{"-n example --context=lab lost ", []string{"progress", "settings"}, compDirectiveNoFileComp},
		{"--kubeconfig /a/config -n example lost ", []string{"progress", "settings"}, compDirectiveNoFileComp},
		{"backup --catch-up s", []string{"settings"}, compDirectiveNoFileComp},
		{"backup progress ", nil, compDirectiveNoFileComp},
		{"restore ", nil, compDirectiveNoFileComp},
		{"query progress --node ", []string{"node-1", "node-2"}, compDirectiveNoFileComp},
		{"query progress -o ", []string{"table", "json", "csv"}, compDirectiveNoFileComp},
		{"lost progress --output ", []string{"table", "json"}, compDirectiveNoFileComp},
		{"backup progress -f ", nil, compDirectiveDefault},
		{"backup progress --kubeconfig ", nil, compDirectiveDefault},
		{"backup progress --context ", nil, compDirectiveNoFileComp},
		{"backup progress --ca", []string{"--catch-up"}, compDirectiveNoFileComp},
		{"backup progress --mystery -", flagNames(), compDirectiveNoFileComp},
	} {
		t.Run(tc.args, func(t *testing.T) {
			got, then := completeArgs(strings.Split(tc.args, " "), names)
			if !slices.Equal(got, tc.want) || then != tc.then {
				t.Errorf("completion offers %v with %d, want %v with %d", got, then, tc.want, tc.then)
			}
		})
	}
}

func TestTheNamesOfTheCluster(t *testing.T) {
	w := newWorld(t)
	w.nodes = []string{"node-2", "node-1", "node-1"}
	server := apiservertest.Start(t, w)
	list := newLister(t.Context(), func(parse completionParse) (dynamic.Interface, string, error) {
		client, err := dynamic.NewForConfig(server.Config())
		return client, parse.namespace, err
	})
	parse := completionParse{namespace: "example"}
	if got := list(parse, false); !slices.Equal(got, []string{"progress", "settings"}) {
		t.Errorf("the Databases are %v", got)
	}
	if got := list(parse, true); !slices.Equal(got, []string{"node-1", "node-2"}) {
		t.Errorf("the nodes are %v", got)
	}
	parse.namespace = "other"
	if got := append(list(parse, false), list(parse, true)...); len(got) != 0 {
		t.Errorf("a namespace that cannot be read has %v", got)
	}
	broken := newLister(t.Context(), func(completionParse) (dynamic.Interface, string, error) { return nil, "", errors.New("no cluster") })
	if got := broken(parse, false); got != nil {
		t.Errorf("without a cluster there is %v", got)
	}
}

func TestKubeClientFactory(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config")
	check(t, os.WriteFile(config, []byte(`{"apiVersion":"v1","kind":"Config","clusters":[{"name":"lab","cluster":{"server":"https://lab.example"}}],
		"contexts":[{"name":"lab","context":{"cluster":"lab","namespace":"films"}}]}`), 0o600))
	_, namespace, err := kubeClientFactory(completionParse{kubeconfig: config, context: "lab"})
	check(t, err)
	if namespace != "films" {
		t.Errorf("the namespace is %q", namespace)
	}
	_, namespace, err = kubeClientFactory(completionParse{kubeconfig: config, context: "lab", namespace: "example"})
	check(t, err)
	if namespace != "example" {
		t.Errorf("the namespace is %q", namespace)
	}
	_, _, err = kubeClientFactory(completionParse{kubeconfig: config, context: "missing"})
	failsWith(t, err, "missing")
}

func TestRunComplete(t *testing.T) {
	var out strings.Builder
	check(t, runComplete(context.Background(), []string{"back"}, &out))
	if out.String() != "backup\n:4\n" {
		t.Errorf("completion printed %q", out.String())
	}
}

func TestCompletionScript(t *testing.T) {
	out, _, err := alone(t, "completion", "bash")
	check(t, err)
	if !strings.Contains(out, "kubectl-liken-sqlite __complete") && !strings.Contains(out, "__complete") || strings.Contains(out, "display") {
		t.Errorf("the script is %s", out)
	}
	_, err = os.Stat("kubectl_complete-liken-sqlite")
	check(t, err)
}

// TestCompletionThroughTheCommand is what kubectl and the script call.
func TestCompletionThroughTheCommand(t *testing.T) {
	for args, want := range map[string]string{"q": "query\n:4\n", "": "query\nbackup\nlost\n:4\n"} {
		words := append([]string{"__complete"}, strings.Fields(args)...)
		out, said, err := alone(t, words...)
		check(t, err)
		if out != want || said != "" {
			t.Errorf("%v prints %q, and says %q, want %q", words, out, said, want)
		}
	}
}
