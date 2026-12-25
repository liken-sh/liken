package main

// containercatalog.go is how a container finds its copy of the catalog: the
// agent of its pod, or the volume of a Database.

import (
	"context"
	"net/http"
	"os"
)

// The variables of a container whose catalog is a Database of sqlite-operator.
// The first is the directory of the volume. The second is the file for the
// marks of a walk, which the containers of one Job share.
const (
	catalogDatabaseVariable = "LIBRARY_CATALOG_DATABASE"
	walkMarksVariable       = "LIBRARY_WALK_MARKS"
)

// catalogInDatabase says whether the catalog of this container is a Database.
func catalogInDatabase() bool { return os.Getenv(catalogDatabaseVariable) != "" }

// openContainerCatalog opens the catalog that the environment names, and says
// where it is. The container keeps it until its process ends.
func openContainerCatalog(client *http.Client) (catalog *Catalog, place string, err error) {
	if dir := os.Getenv(catalogDatabaseVariable); dir != "" {
		catalog, _, err := openCatalogFile(context.Background(), dir, os.Getenv(walkMarksVariable))
		return catalog, dir, err
	}
	api := os.Getenv(catalogAPIVariable)
	if api == "" {
		api = defaultCatalogAPI
	}
	return NewCatalog(api, client), api, nil
}
