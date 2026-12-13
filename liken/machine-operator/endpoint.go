package main

import (
	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/machine"
)

// localAPIEndpoint returns the API server URL that the operator uses
// in place of the service VIP from the pod's environment. With no
// cluster document it returns "", and the caller uses the VIP. The VIP
// goes through iptables NAT, which pins each connection to one API
// server. When that server's machine dies without closing its
// connections, each pinned connection waits for a timeout, and that
// can last long enough for the heartbeats of healthy machines to lapse
// and for them to be reported Lost.
//
// The pod runs on the host network, so localhost is the machine
// itself. A leader runs an API server on 6443. A follower runs the k3s
// agent's load balancer on 6444, which checks the health of every API
// server and fails over between them. The machine's kubelet uses the
// same endpoints.
func localAPIEndpoint(seed *cluster.Cluster, name string, bootFacts *machine.MachineStatus) string {
	if seed == nil {
		return ""
	}
	// After promotion or demotion, the image still lists the original
	// leaders. Init records the role it used to start k3s in the facts.
	role := seed.Role(name)
	if bootFacts != nil && (bootFacts.Role == api.RoleLeader || bootFacts.Role == api.RoleFollower) {
		role = bootFacts.Role
	}
	if role == api.RoleLeader {
		return "https://127.0.0.1:6443"
	}
	return "https://127.0.0.1:6444"
}
