package api

import "regexp"

var transferIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// SyncTransferIDValid reports whether id is a lowercase UUID.
func SyncTransferIDValid(id string) bool {
	return transferIDPattern.MatchString(id)
}
