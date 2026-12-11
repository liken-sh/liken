package main

import (
	"os"
	"path/filepath"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/liken-sh/liken/liken/api"
)

// With a log key, k3s runs itself again as a child to write the log
// file, and the parent sends READY=1 for the child before k3s is
// ready (pkg/cli/cmds/log_linux.go in k3s). A restart would then end
// while k3s is still down.
func TestNoK3sConfigurationSetsLog(t *testing.T) {
	files := map[string][]byte{}
	for _, name := range []string{"config.yaml", "agent.yaml"} {
		raw, err := os.ReadFile(filepath.Join("..", "image", "etc", "rancher", "k3s", name))
		if err != nil {
			t.Fatalf("reading the shipped k3s configuration: %v", err)
		}
		files[name] = raw
	}
	for _, role := range []api.Role{api.RoleLeader, api.RoleFollower} {
		for _, debug := range []bool{false, true} {
			drop := k3sBootConfig(k3sBootInputs{role: role, clusterDoc: labCluster(), nodeIP: "10.10.0.2",
				nodeInterface: "eth1", haveToken: true, debug: debug})
			files["the drop-in of a "+string(role)+" with debug "+map[bool]string{false: "off", true: "on"}[debug]] = []byte(drop)
		}
	}

	for name, raw := range files {
		var keys map[string]any
		if err := yaml.Unmarshal(raw, &keys); err != nil {
			t.Fatalf("parsing %s: %v", name, err)
		}
		if _, set := keys["log"]; set {
			t.Errorf("%s sets log, want no log key, because k3s would then send READY=1 before it is ready", name)
		}
	}
}
