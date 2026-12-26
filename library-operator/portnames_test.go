package main

// The API server refuses a pod whose port name is not an IANA service
// name, so a pod with such a name is never created. This test builds each
// pod with a port and checks the name.

import (
	"regexp"
	"testing"
)

// An IANA service name: at most 15 characters of lowercase letters,
// digits, and single hyphens, with at least one letter, and no hyphen at
// either end.
var serviceName = regexp.MustCompile(`^[a-z0-9]([a-z0-9]|-[a-z0-9])*$`)

func validServiceName(name string) bool {
	return len(name) <= 15 && serviceName.MatchString(name) && regexp.MustCompile(`[a-z]`).MatchString(name)
}

func TestEveryPortOfEveryPodHasAServiceName(t *testing.T) {
	catalog := jellyfinCatalog()
	for _, pod := range []*Pod{testJellyfinPod(catalog), testScreenPod(denScreen(), nil)} {
		t.Run(pod.Metadata.Name, func(t *testing.T) {
			for _, container := range pod.Spec.Containers {
				if len(container.Ports) == 0 {
					t.Errorf("container %s has no port", container.Name)
				}
				for _, port := range container.Ports {
					if !validServiceName(port.Name) {
						t.Errorf("container %s: port name %q is not an IANA service name", container.Name, port.Name)
					}
				}
			}
		})
	}
}
