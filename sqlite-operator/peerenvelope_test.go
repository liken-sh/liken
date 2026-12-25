package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/liken-sh/liken/sqlite-operator/peers"
	"github.com/liken-sh/liken/sqlite-operator/replica"
)

func TestParseUID(t *testing.T) {
	for text, ok := range map[string]bool{
		databaseUID:                              true,
		"00000000-0000-0000-0000-000000000000":   false, // the one of a greeting
		strings.ToUpper("a" + databaseUID[1:]):   false,
		"../../../../etc":                        false,
		strings.ReplaceAll(databaseUID, "-", ""): false,
	} {
		u, err := parseUID(text)
		equal(t, err == nil, ok)
		if ok {
			equal(t, u.String(), text)
		}
	}
}

func TestAnEnvelopeNamesItsCopy(t *testing.T) {
	to, body, ok := open(envelope(mustUID(databaseUID), []byte("body")))
	equal(t, ok, true)
	equal(t, to.String(), databaseUID)
	equal(t, string(body), "body")
	_, _, ok = open([]byte("short"))
	equal(t, ok, false)
	// The largest message of the logic has to fit into a frame.
	if largest := len(uid{}) + replica.MaxMessage; largest > peers.MaxBody {
		t.Errorf("a message has up to %d bytes, and a frame up to %d", largest, peers.MaxBody)
	}
}

func TestAGreetingOfAnotherProtocol(t *testing.T) {
	g := greeting{Protocol: replica.Protocol, Copies: map[uid]holding{mustUID(databaseUID): {Durable: true, Whole: true, Schema: "ab"}}}
	back, err := decodeGreeting(g.encode())
	check(t, err)
	equal(t, back, g)
	g.Protocol++
	_, err = decodeGreeting(g.encode())
	equal(t, errors.Is(err, replica.ErrProtocol), true)
	_, err = decodeGreeting([]byte("{"))
	equal(t, err != nil && !errors.Is(err, replica.ErrProtocol), true)
}
