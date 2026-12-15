package main

import (
	"errors"
	"fmt"

	"github.com/liken-sh/liken/kubernetes/apiclient"
	"github.com/liken-sh/liken/liken/api"
	"github.com/liken-sh/liken/liken/cluster"
)

const (
	fluxSourceCollection = "/apis/source.toolkit.fluxcd.io/v1/namespaces/" + fluxNamespace + "/gitrepositories"
	fluxTargetCollection = "/apis/kustomize.toolkit.fluxcd.io/v1/namespaces/" + fluxNamespace + "/kustomizations"
	fluxTransferMark     = "liken.sh/flux-sync-transfer"
	fluxTermMark         = "liken.sh/flux-sync-term"
	fluxSuspensionMark   = "liken.sh/flux-sync-suspension"
)

type fluxMetadata struct {
	api.ObjectMeta    `json:",inline"`
	Namespace         string `json:"namespace"`
	DeletionTimestamp string `json:"deletionTimestamp"`
}

type fluxSource struct {
	Metadata fluxMetadata           `json:"metadata"`
	Spec     cluster.FluxSourceSpec `json:"spec"`
	Status   struct {
		ObservedGeneration int64           `json:"observedGeneration"`
		Conditions         []api.Condition `json:"conditions"`
		Artifact           struct {
			Revision string `json:"revision"`
		} `json:"artifact"`
	} `json:"status"`
}

type fluxTarget struct {
	Metadata fluxMetadata `json:"metadata"`
	Spec     struct {
		cluster.FluxSyncSpec `json:",inline"`
		Suspend              bool `json:"suspend"`
	} `json:"spec"`
	Status struct {
		Inventory struct {
			Entries []struct {
				ID string `json:"id"`
			} `json:"entries"`
		} `json:"inventory"`
	} `json:"status"`
}

type fluxPair struct {
	source *fluxSource
	target *fluxTarget
}

func readFluxPair(c *apiclient.Client) (fluxPair, error) {
	source, err := apiclient.Get[fluxSource](c, fluxSourceCollection+"/"+fluxSyncName)
	if err != nil && !errors.Is(err, apiclient.ErrNotFound) {
		return fluxPair{}, errors.New("cannot read the flux-system GitRepository")
	}
	target, err := apiclient.Get[fluxTarget](c, fluxTargetCollection+"/"+fluxSyncName)
	if err != nil && !errors.Is(err, apiclient.ErrNotFound) {
		return fluxPair{}, errors.New("cannot read the flux-system Kustomization")
	}
	ns, err := apiclient.Get[struct {
		Metadata fluxMetadata `json:"metadata"`
	}](c, fluxNamespacePath)
	if err != nil || ns.Metadata.DeletionTimestamp != "" || ns.Metadata.Annotations[featureAnnotation] != cluster.FeatureFlux {
		return fluxPair{}, errors.New("cannot confirm the liken.sh/feature=flux mark on a live flux-system Namespace")
	}
	return fluxPair{source: source, target: target}, nil
}

func checkFluxAdoption(c *apiclient.Client, doc *cluster.Cluster) error {
	pair, err := readFluxPair(c)
	if err != nil {
		return err
	}
	return pair.check(doc, true)
}

// Until both original UIDs have been stamped and recorded as adopted,
// absence could mean a competing writer deleted one during transfer.
// Later, a replacement must carry the mark set in the create request.
func (p fluxPair) check(doc *cluster.Cluster, adopting bool) error {
	request := doc.Spec.FluxSyncTransfer
	if request == nil || request.Validate() != nil {
		return errors.New("the Flux transfer request is missing or invalid")
	}
	if p.source != nil {
		if err := p.source.Metadata.check(fluxSourceKind, request.ID, request.SourceUID, adopting); err != nil {
			return err
		}
	}
	if p.target != nil {
		if err := p.target.Metadata.check(fluxSyncKind, request.ID, request.SyncUID, adopting); err != nil {
			return err
		}
		if err := p.target.checkInventory(); err != nil {
			return err
		}
	}
	if !adopting {
		return nil
	}
	if p.source == nil || p.target == nil {
		return errors.New("both original Flux sync objects must exist for adoption")
	}
	cfg, err := doc.FluxConfig()
	if err != nil || cfg == nil {
		return errors.New("adoption needs a valid Flux declaration")
	}
	source, target := cfg.SyncObjects()
	if len(source.Differences(p.source.Spec)) != 0 || len(target.Differences(p.target.Spec.FluxSyncSpec)) != 0 {
		return errors.New("the original Flux sync objects differ from the Cluster declaration")
	}
	return nil
}

func (m fluxMetadata) check(kind, id, uid string, adopting bool) error {
	if m.UID == "" || m.ResourceVersion == "" || m.DeletionTimestamp != "" || m.Name != fluxSyncName || m.Namespace != fluxNamespace {
		return fmt.Errorf("cannot confirm the identity of a live flux-system %s", kind)
	}
	for _, key := range []string{"kustomize.toolkit.fluxcd.io/name", "kustomize.toolkit.fluxcd.io/namespace"} {
		if _, present := m.Labels[key]; present {
			return fmt.Errorf("a Kustomization manages the flux-system %s", kind)
		}
	}
	mark := m.Annotations[fluxTransferMark]
	if (mark != "" && mark != id) || (m.UID != uid && (adopting || mark != id)) {
		return fmt.Errorf("the flux-system %s does not belong to this transfer", kind)
	}
	if paused := m.Annotations[fluxSuspensionMark]; paused != "" && paused != id {
		return fmt.Errorf("a different transfer suspended the flux-system %s", kind)
	}
	return nil
}

func (t *fluxTarget) checkInventory() error {
	for _, entry := range t.Status.Inventory.Entries {
		switch entry.ID {
		case "flux-system_flux-system_source.toolkit.fluxcd.io_GitRepository",
			"flux-system_flux-system_kustomize.toolkit.fluxcd.io_Kustomization":
			return fmt.Errorf("the Kustomization %s/%s inventories a sync object", t.Metadata.Namespace, t.Metadata.Name)
		}
	}
	return nil
}
