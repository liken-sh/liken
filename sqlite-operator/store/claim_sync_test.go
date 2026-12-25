package store

import (
	"math/rand/v2"
	"testing"

	"github.com/ncruces/go-sqlite3/vfs"

	"github.com/liken-sh/liken/sqlite-operator/replica"
)

// TestWhatAPeerWasToldSurvivesAPowerCut cuts the power right after the agent
// told a peer that it has a row. The programs commit without a sync, and what
// they do between two answers can hide that something is not on the disk yet.
func TestWhatAPeerWasToldSurvivesAPowerCut(t *testing.T) {
	t.Parallel()
	oneGoroutine(t)
	for name, between := range map[string][]string{
		"a commit": {
			`INSERT INTO t VALUES ('row', 'x')`,
		},
		"a commit that leaves the counter as it was": {
			`BEGIN`, `INSERT INTO t VALUES ('row', 'x')`, leaveNoTrace, `COMMIT`,
		},
		"a commit and a checkpoint": {
			`INSERT INTO t VALUES ('row', 'x')`, `PRAGMA wal_checkpoint(TRUNCATE)`,
		},
		"a checkpoint of what an earlier answer synced": {
			`INSERT INTO t VALUES ('row', 'x')`, askInBetween, `PRAGMA wal_checkpoint(TRUNCATE)`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDisk(t)
			schema := readSchema(t, small)
			s, err := open(t.Context(), Options{Schema: schema, BootID: testBoot}, diskFiles{d})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			program, err := openProgram(diskFiles{d}.name())
			if err != nil {
				t.Fatal(err)
			}
			defer program.Close()
			must(t, program, `PRAGMA synchronous = OFF`)
			must(t, program, `INSERT INTO t VALUES ('before', 'x')`)
			agent := claimant{t, s, nil}
			agent.start()
			agent.told("before")
			for _, statement := range between {
				if statement == askInBetween {
					agent.told("row")
					continue
				}
				must(t, program, statement)
			}
			agent.told("row")
			r := rand.New(rand.NewPCG(1, 2))
			for range 30 {
				image := d.cut(t, len(d.log), r)
				if !hasRow(t, schema, image, "row") {
					t.Fatal("the row is gone, and the peer was told that this copy has it")
				}
			}
		})
	}
}

const askInBetween = "a peer asks"

// leaveNoTrace changes every number that would show the agent an edit.
const leaveNoTrace = `UPDATE liken_state SET seq = seq - 1, stamps = stamps - 1, sealed_edits = sealed_edits - 1`

// claimant is an agent with one peer, which asks for rows.
type claimant struct {
	t    *testing.T
	s    *Store
	copy *replica.Copy
}

func (c *claimant) start() {
	c.t.Helper()
	var err error
	if c.copy, err = replica.Open(c.s, 1, replica.Config{Copies: 2, Durable: true}); err != nil {
		c.t.Fatal(err)
	}
	if _, err := c.copy.SetPeers(1_800_000_000_000, []replica.Peer{{Name: "b", Durable: true}}); err != nil {
		c.t.Fatal(err)
	}
}

// told asks for a row as the peer, and fails without the answer.
func (c *claimant) told(k string) {
	c.t.Helper()
	out, err := c.copy.Receive(1_800_000_000_000, "b", replica.Message{Session: 2, Token: 3, Body: replica.AskRows{Request: 4, Keys: []replica.Key{textKey(k)}}})
	if err != nil {
		c.t.Fatal(err)
	}
	for _, sent := range out.Sends {
		if answer, ok := sent.Message.Body.(replica.TellRows); ok && len(answer.Rows) == 1 {
			return
		}
	}
	c.t.Fatalf("the agent did not send the row %q", k)
}

func textKey(k string) replica.Key {
	return replica.Key{Table: "t", Values: []replica.Value{{Type: replica.Text, Bytes: []byte(k)}}}
}

func hasRow(t *testing.T, schema *Schema, d *disk, k string) (found bool) {
	t.Helper()
	s, err := open(t.Context(), Options{Schema: schema, BootID: "boot-2"}, diskFiles{d})
	if err != nil {
		t.Fatal(err)
	}
	defer vfs.Unregister(d.name)
	defer s.Close()
	if err := s.View(func(tx replica.Tx) (err error) {
		_, found, err = tx.Row(textKey(k))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return found
}
