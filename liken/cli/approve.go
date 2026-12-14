package main

// The operator's Disruption names the exact staged inputs. A
// person's reboot request instead names the running boot and applies
// every change staged by the time that boot ends.

import (
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/machine"
)

// chooseApproval picks which pending entry to approve. A reboot
// applies every staged document at once, so when a reboot-class
// change is pending, approving it covers the rest. Otherwise the
// first entry stands for the operator's aggregate restart request.
func chooseApproval(pending []machine.PendingDisruption) *machine.PendingDisruption {
	for i := range pending {
		if pending[i].Kind == machine.DisruptionReboot {
			return &pending[i]
		}
	}
	if len(pending) > 0 {
		return &pending[0]
	}
	return nil
}

// renderPending reports what the machine waits for, in the shape a
// person reads before deciding to grant: each change's condition and
// reason, its summary with the short hash a grant names, and what
// kind of disruption applies it.
func renderPending(m *machine.Machine) string {
	name := m.Metadata.Name
	pending := m.Status.Pending
	if len(pending) == 0 {
		return fmt.Sprintf("%s has no pending changes\n", name)
	}
	count := fmt.Sprintf("%d pending changes", len(pending))
	if len(pending) == 1 {
		count = "one pending change"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s has %s:\n", name, count)
	for _, p := range pending {
		condition := p.Condition
		if c := api.FindCondition(m.Status.Conditions, p.Condition); c != nil {
			condition = fmt.Sprintf("%s  %s", p.Condition, c.Reason)
		}
		applies := "a reboot applies this, and every other staged change with it"
		if p.Kind == machine.DisruptionRestart {
			applies = "a k3s restart applies this, and the machine does not reboot"
		}
		fmt.Fprintf(&b, "  %s\n  %s (%.12s)\n  %s\n", condition, p.Summary, p.Hash, applies)
	}
	return b.String()
}

// approveReboot is the command: resolve the credential, read the
// machine, report, and grant.
func approveReboot(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("approve-reboot", flag.ContinueOnError)
	server := fs.String("server", "", "the API server address, when cluster.yaml's endpoint is not reachable from here")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 2 {
		return fmt.Errorf("usage: liken approve-reboot [-server URL] <deployment-dir> <machine>")
	}
	kubeconfigPath, err := writeKubeconfig(fs.Arg(0), *server, io.Discard)
	if err != nil {
		return err
	}
	c, err := kubernetes.KubeconfigClient(kubeconfigPath)
	if err != nil {
		return err
	}
	m, err := kubernetes.GetMachine(c, fs.Arg(1))
	if err != nil {
		return err
	}
	choice := chooseApproval(m.Status.Pending)
	if current := api.FindCondition(m.Status.Conditions, "NodeCurrent"); choice == nil && current != nil && current.Reason == "DemotionPending" {
		choice = &machine.PendingDisruption{Condition: "NodeCurrent", Kind: machine.DisruptionReboot}
	} else {
		fmt.Fprint(out, renderPending(m))
	}
	if choice == nil {
		return nil
	}
	approved, err := approveRequest(c, m, choice, out)
	if err != nil {
		return fmt.Errorf("approving the Disruption: %w", err)
	}
	if approved == "" {
		return fmt.Errorf("no Disruption covers the change yet. machine-operator creates one on its next pass, so run the command again in a moment")
	}
	fmt.Fprintf(out, "\napproved: Disruption %s\n", approved)
	return nil
}
