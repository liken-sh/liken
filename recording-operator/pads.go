package main

// The port with the pads of a MIDI keyboard that do what keys of the page do. The
// listener reads them with the notes, and studio-control does what a hit says.

import (
	"fmt"
	"slices"
)

// portOfPads returns the port with the pads, or why there is none. A port that isn't
// there has no node.
func portOfPads(ports []heardPort, studioName, name string) (heardPort, *waiting) {
	named := slices.DeleteFunc(slices.Clone(ports), func(p heardPort) bool { return !slices.Contains(p.names, name) })
	switch {
	case len(named) == 0:
		return heardPort{}, &waiting{reasonPortNotFound, fmt.Sprintf("No instrument of the Studio %s has a playedFrom port with the name %q", studioName, name)}
	case len(named) > 1:
		return heardPort{}, &waiting{reasonPortAmbiguous, fmt.Sprintf("The Studio %s has %d different playedFrom ports with the name %q. Give the one with the pads a name of its own", studioName, len(named), name)}
	case named[0].node == "":
		return named[0], &waiting{reasonPortsMissing, fmt.Sprintf("No device is on the port %s now. Turn the keyboard on and check its cable", name)}
	}
	return named[0], nil
}
