package cluster

import (
	"fmt"
	"path"
	"strings"
	"time"
)

const fluxSystem = "flux-system"

// FluxSourceSpec is the part of a GitRepository that selects the
// source. A live object can name another Git reference that overrides
// the branch even when the branch still matches the Cluster.
type FluxSourceSpec struct {
	URL      string `json:"url"`
	Interval string `json:"interval"`
	Ref      struct {
		Branch string `json:"branch"`
		Tag    string `json:"tag,omitempty"`
		SemVer string `json:"semver,omitempty"`
		Name   string `json:"name,omitempty"`
		Commit string `json:"commit,omitempty"`
	} `json:"ref"`
	SecretRef struct {
		Name string `json:"name"`
	} `json:"secretRef"`
}

// FluxSyncSpec covers the fields that liken declares in the
// Kustomization. A missing prune setting cannot confirm that the
// cluster's explicit choice to keep objects is in effect.
type FluxSyncSpec struct {
	Interval  string `json:"interval"`
	Path      string `json:"path"`
	Prune     *bool  `json:"prune"`
	SourceRef struct {
		Kind      string `json:"kind"`
		Name      string `json:"name"`
		Namespace string `json:"namespace,omitempty"`
	} `json:"sourceRef"`
}

// SyncObjects is the common contract between the file init seeds
// and the live pair that the elected cluster operator checks.
func (cfg *FluxConfig) SyncObjects() (FluxSourceSpec, FluxSyncSpec) {
	source := FluxSourceSpec{URL: cfg.Repository, Interval: "1m0s"}
	source.Ref.Branch = cfg.Branch
	source.SecretRef.Name = fluxSystem

	sync := FluxSyncSpec{Interval: "10m0s", Path: "./", Prune: new(cfg.Prune)}
	if cfg.Path != "." {
		sync.Path += strings.TrimPrefix(cfg.Path, "./")
	}
	sync.SourceRef.Kind = "GitRepository"
	sync.SourceRef.Name = fluxSystem
	return source, sync
}

// SyncManifest quotes the declared strings so YAML syntax in the
// repository URL, branch or path cannot change the document.
func (cfg *FluxConfig) SyncManifest() []byte {
	source, sync := cfg.SyncObjects()
	return fmt.Appendf(nil, `# Rendered by liken from the Cluster document's flux declaration.
# liken re-renders these two objects on every boot, so a copy in git
# would fight this one. A repository that carries its own copies must
# declare prune: "false" in the Cluster document.
apiVersion: source.toolkit.fluxcd.io/v1
kind: GitRepository
metadata:
  name: flux-system
  namespace: flux-system
spec:
  interval: %s
  url: %q
  ref:
    branch: %q
  secretRef:
    name: %s
---
apiVersion: kustomize.toolkit.fluxcd.io/v1
kind: Kustomization
metadata:
  name: flux-system
  namespace: flux-system
spec:
  interval: %s
  path: %q
  prune: %t
  sourceRef:
    kind: %s
    name: %s
`, source.Interval, source.URL, source.Ref.Branch, source.SecretRef.Name,
		sync.Interval, sync.Path, *sync.Prune, sync.SourceRef.Kind, sync.SourceRef.Name)
}

// Differences names the fields that disagree, keeping the actual
// values out of status and Events.
func (want FluxSourceSpec) Differences(live FluxSourceSpec) []string {
	var diff fluxDifferences
	diff.check("url", want.URL == live.URL)
	diff.check("interval", sameInterval(want.Interval, live.Interval))
	diff.check("ref.branch", want.Ref.Branch == live.Ref.Branch)
	diff.check("ref.tag", want.Ref.Tag == live.Ref.Tag)
	diff.check("ref.semver", want.Ref.SemVer == live.Ref.SemVer)
	diff.check("ref.name", want.Ref.Name == live.Ref.Name)
	diff.check("ref.commit", want.Ref.Commit == live.Ref.Commit)
	diff.check("secretRef.name", want.SecretRef.Name == live.SecretRef.Name)
	return diff
}

// Differences treats a reference without a namespace as a reference
// to the Kustomization's own namespace, as Flux does.
func (want FluxSyncSpec) Differences(live FluxSyncSpec) []string {
	var diff fluxDifferences
	diff.check("interval", sameInterval(want.Interval, live.Interval))
	diff.check("path", path.Clean(want.Path) == path.Clean(live.Path))
	diff.check("prune", want.Prune != nil && live.Prune != nil && *want.Prune == *live.Prune)
	diff.check("sourceRef.kind", want.SourceRef.Kind == live.SourceRef.Kind)
	diff.check("sourceRef.name", want.SourceRef.Name == live.SourceRef.Name)
	diff.check("sourceRef.namespace", live.SourceRef.Namespace == "" || live.SourceRef.Namespace == fluxSystem)
	return diff
}

type fluxDifferences []string

func (d *fluxDifferences) check(field string, matches bool) {
	if !matches {
		*d = append(*d, field)
	}
}

func sameInterval(want, live string) bool {
	a, err := time.ParseDuration(want)
	b, liveErr := time.ParseDuration(live)
	return err == nil && liveErr == nil && a == b
}
