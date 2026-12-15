package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"reflect"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/liken/cluster"
	"github.com/liken-sh/liken/liken/kubernetes"
)

const fluxLeaseCollection = "/apis/coordination.k8s.io/v1/namespaces/" + leaseNamespace + "/leases"

type fluxTerm struct {
	Holder, LeaseUID, PodUID string
	Transitions              int64
}

// The pod UID comes from the downward API. An old pod template may
// omit it. Such a leader can run the fleet but cannot take over Flux.
func currentFluxTerm(c *apiclient.Client, holder string) (fluxTerm, error) {
	return readFluxTerm(c, holder, os.Getenv("LIKEN_POD_UID"))
}

func readFluxTerm(c *apiclient.Client, holder, podUID string) (fluxTerm, error) {
	if holder == "" || podUID == "" {
		return fluxTerm{}, errors.New("the operator needs its election identity and pod UID to manage Flux")
	}
	const path = fluxLeaseCollection + "/" + leaseName
	var lease struct {
		Metadata struct {
			UID               string `json:"uid"`
			DeletionTimestamp string `json:"deletionTimestamp"`
		} `json:"metadata"`
		Spec struct {
			Holder      string `json:"holderIdentity"`
			Transitions *int64 `json:"leaseTransitions"`
		} `json:"spec"`
	}
	err := c.RequestJSON(http.MethodGet, path, nil, &lease)
	if err != nil {
		return fluxTerm{}, errors.New("cannot read the cluster operator Lease")
	}
	if lease.Metadata.UID == "" || lease.Metadata.DeletionTimestamp != "" || lease.Spec.Transitions == nil || *lease.Spec.Transitions < 0 || lease.Spec.Holder != holder {
		return fluxTerm{}, errors.New("cannot confirm this operator holds the current Lease")
	}
	return fluxTerm{Holder: holder, LeaseUID: lease.Metadata.UID, PodUID: podUID, Transitions: *lease.Spec.Transitions}, nil
}

// A timed-out source patch can arrive after the same leader has
// reverted the declaration and resumed the previous path. Stamp both
// objects for each generation before changing either spec. A late
// patch then carries an obsolete resourceVersion, even after a revert.
func (t fluxTerm) stamp(doc *cluster.Cluster) string {
	return fmt.Sprintf("%s/%d/%s/%d", t.LeaseUID, t.Transitions, doc.Metadata.UID, doc.Metadata.Generation)
}

// Read the target first. If a paused leader reads a successor's
// resourceVersion, it must also see the change of Lease. If its request
// was already in flight, the successor's stamp changes resourceVersion
// and the API server rejects the old patch.
func (t fluxTerm) confirm(c *apiclient.Client, doc *cluster.Cluster) error {
	live, err := kubernetes.GetCluster(c, doc.Metadata.Name)
	if err != nil {
		return errors.New("cannot confirm the current Cluster declaration")
	}
	before, after := doc.Status.FluxSyncTransfer, live.Status.FluxSyncTransfer
	if doc.Metadata.UID == "" || live.Metadata.UID != doc.Metadata.UID || live.Metadata.Name != doc.Metadata.Name ||
		live.Metadata.Generation != doc.Metadata.Generation || !reflect.DeepEqual(live.Spec, doc.Spec) ||
		before.ActiveID != after.ActiveID || before.ApprovedID != after.ApprovedID || before.AdoptedID != after.AdoptedID {
		return errors.New("the Cluster or its Flux transfer changed during the pass")
	}
	current, err := readFluxTerm(c, t.Holder, t.PodUID)
	if err != nil {
		return err
	}
	if current != t {
		return errors.New("the cluster operator Lease changed during the pass")
	}
	return nil
}
