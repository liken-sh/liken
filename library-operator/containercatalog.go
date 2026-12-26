package main

// containercatalog.go is how a container finds its copy of the catalog, in the
// volume of the Database.

import (
	"context"
	"fmt"
	"os"
)

// The variables of a container that uses the catalog. The first is the
// directory of the Database's volume. The second is the file for the marks of a
// walk, which the containers of one Job share.
const (
	catalogDatabaseVariable = "LIBRARY_CATALOG_DATABASE"
	walkMarksVariable       = "LIBRARY_WALK_MARKS"
)

// openContainerCatalog opens the catalog that the environment names. The
// container keeps it until its process ends.
func openContainerCatalog() (*Catalog, error) {
	dir := os.Getenv(catalogDatabaseVariable)
	if dir == "" {
		return nil, fmt.Errorf("%s is unset, and it must name the directory of the catalog's Database", catalogDatabaseVariable)
	}
	catalog, _, err := openCatalogFile(context.Background(), dir, os.Getenv(walkMarksVariable))
	return catalog, err
}
