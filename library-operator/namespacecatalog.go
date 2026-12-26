package main

// namespacecatalog.go holds the Catalog wire type, the namespaced resource
// that a namespace has exactly one of. It says on which nodes the namespace's
// two Databases are kept, and what the screens get. It is hand-written, like
// the Library type in api.go.

import (
	"fmt"
	"sort"
	"strings"
)

// The Catalog shares the Library's group and version.
const catalogAPIVersion = libraryAPIVersion

// A Catalog is the namespace's declaration of where the shared catalog is
// stored. The operator reads the spec and writes the status. The Go type is
// NamespaceCatalog because the client in catalog.go already holds the Catalog
// name.
type NamespaceCatalog struct {
	APIVersion string        `json:"apiVersion,omitempty"`
	Kind       string        `json:"kind,omitempty"`
	Metadata   ObjectMeta    `json:"metadata"`
	Spec       CatalogSpec   `json:"spec"`
	Status     CatalogStatus `json:"status"`
}

type CatalogList struct {
	Metadata ListMeta           `json:"metadata"`
	Items    []NamespaceCatalog `json:"items"`
}

type CatalogSpec struct {
	// Where the catalog's Database keeps its copies.
	Storage DurableCopies `json:"storage,omitzero"`
	// The same for the Database of the watch history (progressCopies).
	Progress DurableCopies `json:"progress,omitzero"`
	// The settings every screen pod in the namespace takes.
	Screens CatalogScreens `json:"screens,omitzero"`
	// The Jellyfin server this namespace keeps progress with.
	Jellyfin *CatalogJellyfin `json:"jellyfin,omitempty"`
	// The themes of the calendar the screens offer, each between two dates. A
	// nil list is the default, and an empty list is no season.
	Seasons []CatalogSeason `json:"seasons,omitzero"`
	// The subgenres the home page can have a strip of. There is no default, so
	// a Catalog that names none has none.
	Subgenres []CatalogSubgenre `json:"subgenres,omitempty"`
}

// The Jellyfin server the namespace keeps a person's playback position the
// same with, in both directions. The block is optional. A Catalog that names
// one makes the operator stand the jellyfin pod and its Service beside the
// progress store. A Catalog that names none stands neither, and the operator
// deletes the pair it stood before.
//
// URL is the server's address inside the cluster. SecretRef names the Secret
// that holds one administrator API key, and the key reaches the pod through a
// secretKeyRef, the way a provider key reaches an enricher.
type CatalogJellyfin struct {
	URL       string       `json:"url"`
	SecretRef SecretKeyRef `json:"secretRef"`
}

// The screens' half of the Catalog. StorageClassName classes the claim of a
// screen's art. An empty value makes the operator omit the class, so the
// cluster's default StorageClass binds the claim.
type CatalogScreens struct {
	StorageClassName string          `json:"storageClassName,omitempty"`
	ArtCache         CatalogArtCache `json:"artCache,omitzero"`
}

// The volume a screen's browser keeps its scaled art on, which it
// draws the wall from after a restart.
type CatalogArtCache struct {
	Size string `json:"size,omitempty"`
}

// The two Databases, the screens and the claims they run on, and the
// conditions.
type CatalogStatus struct {
	// The two Databases, each absent while the operator cannot read it.
	Catalog  *CatalogDatabase `json:"catalog,omitempty"`
	Progress *CatalogDatabase `json:"progress,omitempty"`
	Screens  []CatalogScreen  `json:"screens,omitempty"`
	// the Jellyfin half of the status, which a Catalog that names no
	// server does not carry.
	Jellyfin   *CatalogJellyfinStatus `json:"jellyfin,omitempty"`
	Conditions []Condition            `json:"conditions,omitempty"`
}

// CatalogDatabase is one Database of the Catalog: its name, and how many of its
// durable copies are ready.
type CatalogDatabase struct {
	Database     string `json:"database"`
	ReadyKeepers int    `json:"readyKeepers"`
}

// what the namespace's Jellyfin server has given the progress store. Server
// is the URL the backfill ran against, so a Catalog that names another server
// runs the backfill again. Backfill is where that one-time run stands, and
// Backfilled is when it finished, absent until it did.
type CatalogJellyfinStatus struct {
	Server     string `json:"server"`
	Backfill   string `json:"backfill"`
	Backfilled string `json:"backfilled,omitempty"`
}

// the four states the backfill takes: it waits for the progress store, it
// runs, it gave up past its backoff, and it finished.
const (
	backfillPending  = "Pending"
	backfillRunning  = "Running"
	backfillFailed   = "Failed"
	backfillFinished = "Finished"
)

// One screen pod of the namespace: the Player it draws for, the claim
// its art cache is on, the node it runs on, and its phase.
type CatalogScreen struct {
	Player   string `json:"player,omitempty"`
	ArtClaim string `json:"artClaim,omitempty"`
	Node     string `json:"node,omitempty"`
	Phase    string `json:"phase,omitempty"`
}

// The default art cache size. The claim also has the index of the dialogue
// search.
const defaultArtCacheSize = "3Gi"

// artCacheSize is the size a screen's art claim takes: the Catalog's
// own value, or the default when it names none.
func artCacheSize(catalog *NamespaceCatalog) string {
	if catalog.Spec.Screens.ArtCache.Size != "" {
		return catalog.Spec.Screens.ArtCache.Size
	}
	return defaultArtCacheSize
}

// The condition this operator publishes on a Catalog, and the reasons
// it takes. Ready reports whether the catalog and the watch history are served.
const (
	catalogConditionReady = "Ready"

	catalogReasonStanding     = "Standing"
	catalogReasonManyCatalogs = "ManyCatalogs"
	// The API server serves no Databases, because sqlite-operator is not
	// installed.
	catalogReasonDatabasesNotServed = "DatabasesNotServed"
	// sqlite-operator says that a Database cannot be used yet.
	catalogReasonDatabaseNotReady = "DatabaseNotReady"
	// The progress Database is empty, and the claim on which an earlier release
	// kept the watch history is still there.
	catalogReasonProgressNotImported = "ProgressNotImported"
	// The copies of the reporter or of the recorder do not have the rows yet.
	catalogReasonCatchingUp = "CatchingUp"
	// The reporter or the recorder has not started, or the kubelet ended it and
	// it waits for its replacement (endedpods.go).
	catalogReasonPodPending = "PodPending"
	catalogReasonPodFailed  = "PodFailed"
)

// catalogChoice is the namespace's single Catalog, or the reason a Library
// cannot proceed without exactly one. It is a binding-like value: a nil
// catalog carries the reason and message a Library's Ready condition
// reports.
type catalogChoice struct {
	catalog *NamespaceCatalog
	// The Catalog's reporter, as the pass read it, or nil when there is none.
	pod     *Pod
	reason  string
	message string
}

// singleCatalog reduces a namespace's Catalog objects to the one the
// operator uses. There are three answers: no Catalog, exactly one, and more
// than one. The operator uses the single one and refuses to stand two.
func singleCatalog(catalogs []*NamespaceCatalog) catalogChoice {
	switch len(catalogs) {
	case 0:
		return catalogChoice{reason: reasonNoCatalog, message: "the namespace has no Catalog"}
	case 1:
		return catalogChoice{catalog: catalogs[0]}
	default:
		return catalogChoice{reason: reasonManyCatalogs, message: manyCatalogsMessage(catalogs)}
	}
}

// manyCatalogsMessage names the conflict a person reads to fix it: the
// count and the names of the Catalogs in the namespace.
func manyCatalogsMessage(catalogs []*NamespaceCatalog) string {
	names := make([]string, 0, len(catalogs))
	for _, catalog := range catalogs {
		names = append(names, catalog.Metadata.Name)
	}
	sort.Strings(names)
	return fmt.Sprintf("the namespace has %d Catalogs (%s); the operator stands none until one remains",
		len(catalogs), strings.Join(names, ", "))
}

// catalogsByNamespace groups the cluster's Catalogs by namespace, each list
// sorted by name, so the choice and its messages read the same way every
// pass.
func catalogsByNamespace(catalogs []NamespaceCatalog) map[string][]*NamespaceCatalog {
	byNamespace := map[string][]*NamespaceCatalog{}
	for index := range catalogs {
		catalog := &catalogs[index]
		byNamespace[catalog.Metadata.Namespace] = append(byNamespace[catalog.Metadata.Namespace], catalog)
	}
	for namespace := range byNamespace {
		list := byNamespace[namespace]
		sort.Slice(list, func(one, other int) bool {
			return list[one].Metadata.Name < list[other].Metadata.Name
		})
	}
	return byNamespace
}
