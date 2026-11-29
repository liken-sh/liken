package main

// The API server refuses a pod whose port name is not an IANA service
// name, so a copy with such a name is never created and its store runs a
// copy short. These tests build every copy the operator stands and check
// each name.

import (
	"regexp"
	"slices"
	"testing"
)

// An IANA service name: at most 15 characters of lowercase letters,
// digits, and single hyphens, with at least one letter, and no hyphen at
// either end.
var serviceName = regexp.MustCompile(`^[a-z0-9]([a-z0-9]|-[a-z0-9])*$`)

func validServiceName(name string) bool {
	return len(name) <= 15 && serviceName.MatchString(name) && regexp.MustCompile(`[a-z]`).MatchString(name)
}

func TestEveryPortOfEveryCopyHasAServiceName(t *testing.T) {
	cases := []struct {
		name   string
		build  storeCopyBuilder
		index  int
		copies int
	}{
		{name: "catalog copy 0 of 3", build: catalogCopyOf, index: 0, copies: 3},
		{name: "catalog copy 2 of 3", build: catalogCopyOf, index: 2, copies: 3},
		{name: "catalog copy 0 of 1", build: catalogCopyOf, index: 0, copies: 1},
		{name: "progress copy 0 of 3", build: progressCopyOf, index: 0, copies: 3},
		{name: "progress copy 2 of 3", build: progressCopyOf, index: 2, copies: 3},
		{name: "progress copy 0 of 1", build: progressCopyOf, index: 0, copies: 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pod := c.build(housekeepingCatalog(), c.index, c.copies)

			for _, container := range append(slices.Clone(pod.Spec.InitContainers), pod.Spec.Containers...) {
				for _, port := range container.Ports {
					if !validServiceName(port.Name) {
						t.Errorf("container %s: port name %q is not an IANA service name", container.Name, port.Name)
					}
				}
			}
		})
	}
}
