package main

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// uid is the UID of a Database, which Kubernetes writes as a UUID. It names
// a copy on the wire. The zero one is no Database: its message is a greeting.
type uid [16]byte

func parseUID(s string) (u uid, err error) {
	digits := strings.ReplaceAll(s, "-", "")
	if _, err := hex.Decode(u[:], []byte(digits)); err != nil || len(digits) != 32 || u.String() != s || u == (uid{}) {
		return uid{}, fmt.Errorf("the UID %q is not a UUID in lower case", s)
	}
	return u, nil
}

func (u uid) String() string {
	return fmt.Sprintf("%x-%x-%x-%x-%x", u[:4], u[4:6], u[6:8], u[8:10], u[10:])
}

// envelope is the form of a message between two agents: the UID, and then
// one message of replica or a greeting.
func envelope(to uid, body []byte) []byte {
	return append(to[:], body...)
}

func open(message []byte) (to uid, body []byte, ok bool) {
	if len(message) < len(to) {
		return uid{}, nil, false
	}
	copy(to[:], message)
	return to, message[len(to):], true
}

// greeting is what an agent says about itself when a link starts, and again
// when it changes. It always has everything, so only the last one counts.
type greeting struct {
	Protocol uint64 `json:"protocol"`
	// Revision orders the greetings of one life of an agent. An older one can
	// wait in the queue of a link until after the next link started.
	Revision uint64          `json:"revision"`
	Copies   map[uid]holding `json:"copies"`
}

// holding is one copy of an agent.
type holding struct {
	// Durable is whether the node matches durable.nodeSelector.
	Durable bool `json:"durable,omitempty"`
	// Whole is whether the copy has caught up since its file was new.
	Whole bool `json:"whole,omitempty"`
	// Closed is whether the copy takes and gives no rows now, for example because its
	// disk is full. Its rows are safe, and it holds up nobody who can do without it.
	Closed bool `json:"closed,omitempty"`
	// Schema is a checksum of the schema that the copy uses. A peer that sees
	// another one compares, because this copy can now take the rows that it
	// refused. Those rows count as safe only after that comparison.
	Schema string `json:"schema,omitempty"`
}

func (u uid) MarshalText() ([]byte, error) { return []byte(u.String()), nil }

func (u *uid) UnmarshalText(text []byte) (err error) {
	*u, err = parseUID(string(text))
	return err
}

func (g greeting) encode() []byte {
	b, err := json.Marshal(g)
	if err != nil {
		panic(err) // It has only numbers, booleans, and UIDs.
	}
	return b
}

func decodeGreeting(b []byte) (g greeting, err error) {
	if err := json.Unmarshal(b, &g); err != nil {
		return greeting{}, fmt.Errorf("reading the greeting of a peer: %w", err)
	}
	if g.Protocol != replica.Protocol {
		return g, fmt.Errorf("%w: it has the version %d and this agent %d", replica.ErrProtocol, g.Protocol, replica.Protocol)
	}
	return g, nil
}
