package main

// The two sets of connections. A connection is what a MidiConnection or a
// claim asks for, between two names. A link is what the kernel has,
// between two ends. Only linksOf turns one into the other. The router is
// changed by links alone, and the status of a MidiPort is made from the
// connections, because a person knows only the names.

// connection is one that somebody asked for, by the names of its two
// ports. A name is that of a MidiPort, or that of a claim's cable.
type connection struct{ from, to string }

// end is a jack or a cable: something that has an address in the router.
// A jack is known by the name of its MidiPort, and a cable by its own.
type end string

// link is a connection in the kernel.
type link struct{ from, to end }

func (l link) String() string { return string(l.from) + " to " + string(l.to) }

// touches reports whether one of the cables is an end of the link.
func (l link) touches(cables map[end]bool) bool { return cables[l.from] || cables[l.to] }

// linksOf returns the links that a connection needs. Every name stands
// for one end, which can be unplugged. The caller finds that out from the
// inventory, because a link whose source is gone still says which
// destination to silence.
func linksOf(c connection) []link { return []link{{end(c.from), end(c.to)}} }
