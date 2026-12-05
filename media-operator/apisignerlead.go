//go:build !pod

package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"k8s.io/client-go/rest"

	"github.com/liken-sh/liken/kubernetes/election"
)

// signerCampaign competes for the Lease media-api-signer, and runs the
// signer for each term that this replica holds it. media-api serves
// the API in every term and between terms, from the leaf that it signs
// from the CA in the Secret.
//
// A lost Lease ends only the term, and the replica competes again. The
// election's default ends the process, which would also end every
// recording that media-api serves, for example when the API server is
// unreachable for longer than the renewal deadline during a restart of
// the control plane. The write guard already refuses each write of a
// term once the last renewal is older than the renewal deadline, so a
// signer that is still stopping cannot write after another replica
// takes the Lease.
type signerCampaign struct {
	lease     *rest.Config
	namespace string
	pod       string
	report    func(line string)
	// term runs the signer until ctx ends, with mayWrite as the write
	// guard of its client. It answers whether the signer's writes have
	// all returned, so that the Lease can be released.
	term func(ctx context.Context, mayWrite func() error) (stopped bool)
}

func (c signerCampaign) run(ctx context.Context) error {
	for ctx.Err() == nil {
		term, lose := context.WithCancel(ctx)
		lead, err := election.Start(ctx, c.lease, election.Options{
			Name:      mediaSignerLease,
			Namespace: c.namespace,
			Pod:       c.pod,
			Report:    c.report,
			Exit:      func(int) { lose() },
		})
		if errors.Is(err, election.ErrStopped) {
			lose()
			return nil
		}
		if err != nil {
			lose()
			return fmt.Errorf("competing for the Lease %s: %w", mediaSignerLease, err)
		}
		stopped := c.term(term, lead.MayWrite)
		lost := ctx.Err() == nil
		lose()
		// After a loss the election has already ended. On a shutdown,
		// the Lease is released only when every write has returned, or
		// it expires.
		if !lost && stopped {
			lead.StepDown()
		}
	}
	return nil
}

// campaignSigner runs the signer in each term that this replica holds
// the Lease media-api-signer, until ctx ends.
func campaignSigner(ctx context.Context, namespace, pod string, report func(string),
	term func(ctx context.Context, mayWrite func() error) bool) {
	if pod == "" {
		fmt.Fprintf(os.Stderr, "%s is unset, so media-api cannot name itself in the Lease %s\n", podNameVariable, mediaSignerLease)
		os.Exit(1)
	}
	config, err := rest.InClusterConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "reading the in-cluster config for the Lease %s: %v\n", mediaSignerLease, err)
		os.Exit(1)
	}
	campaign := signerCampaign{lease: config, namespace: namespace, pod: pod, report: report, term: term}
	if err := campaign.run(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", apiComponent, err)
		os.Exit(1)
	}
}
