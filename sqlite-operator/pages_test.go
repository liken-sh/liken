//go:build !smallpages

package main

import "github.com/liken-sh/liken/sqlite-operator/store"

// testPages is spec.pageSize of the Database in the tests. Nothing stands for the default.
const (
	testPages = 0
	pageBytes = store.DefaultPageSize
)
