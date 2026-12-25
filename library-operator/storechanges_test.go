package main

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/sqlite-operator/notify"
)

// countDials makes the store count the connections to its agent.
func countDials(file *storeFile, dial func(context.Context) (net.Conn, error)) *atomic.Int32 {
	dials := &atomic.Int32{}
	file.agent = notify.NewWithDial(func(ctx context.Context) (net.Conn, error) {
		dials.Add(1)
		return dial(ctx)
	})
	return dials
}

// refusingAgent answers a connection as an agent does that has too many.
func refusingAgent(context.Context) (net.Conn, error) {
	near, far := net.Pipe()
	go func() {
		defer far.Close()
		far.Write([]byte(`{"error": {"reason": "TooManyClients", "message": "The copy has 256 connections already"}}` + "\n"))
	}()
	return near, nil
}

func TestTheFollowersOfAStoreShareAConnection(t *testing.T) {
	dir := databaseVolume(t, catalogSchemaPath)
	synctest.Test(t, func(t *testing.T) {
		file, agent := openTestStore(t, dir)
		dials := countDials(file, agent.Dial)
		var genres, sets atomic.Int32
		following, stop := context.WithCancel(t.Context())
		go file.follow(following, "genres", cursor{}, func() {}, func() { genres.Add(1) })
		synctest.Wait()
		go file.follow(t.Context(), "sets", cursor{}, func() {}, func() { sets.Add(1) })
		synctest.Wait()
		wrote(t, file, writeGenre("movie:tmdb:1", "Drama"),
			statement{sql: `INSERT INTO sets (library, id) VALUES ('media/films', 'set:tmdb:1')`})
		agent.Changed()
		synctest.Wait()
		stop()
		synctest.Wait()
		wrote(t, file, writeGenre("movie:tmdb:2", "Crime"),
			statement{sql: `INSERT INTO sets (library, id) VALUES ('media/films', 'set:tmdb:2')`})
		agent.Changed()
		synctest.Wait()

		if genres.Load() != 1 || sets.Load() != 2 || dials.Load() != 1 {
			t.Errorf("the followers heard of %d and %d changes on %d connections, want 1 and 2 on one",
				genres.Load(), sets.Load(), dials.Load())
		}
	})
}

func TestAFollowerAfterTheLastOneConnectsAgain(t *testing.T) {
	dir := databaseVolume(t, catalogSchemaPath)
	synctest.Test(t, func(t *testing.T) {
		file, agent := openTestStore(t, dir)
		dials := countDials(file, agent.Dial)
		for range 2 {
			following, stop := context.WithCancel(t.Context())
			ended := make(chan error, 1)
			opened := false
			go func() { ended <- file.follow(following, "genres", cursor{}, func() { opened = true }, func() {}) }()
			synctest.Wait()
			stop()
			if err := <-ended; !opened || err == nil {
				t.Errorf("opened = %v and err = %v, want a follower that its context ended", opened, err)
			}
		}

		if dials.Load() != 2 {
			t.Errorf("%d connections, want one for each time that somebody followed", dials.Load())
		}
	})
}

// An agent refuses a connection when it has too many. The follower tries again
// itself, so it has to hear of it.
func TestAFollowerHearsThatItsAgentRefused(t *testing.T) {
	dir := databaseVolume(t, catalogSchemaPath)
	synctest.Test(t, func(t *testing.T) {
		file, _ := openTestStore(t, dir)
		countDials(file, refusingAgent)

		err := file.follow(t.Context(), "genres", cursor{}, func() {}, func() {})

		if refused, ok := errors.AsType[*notify.Error](err); !ok || refused.Reason != "TooManyClients" {
			t.Errorf("err = %v, want the refusal of the agent", err)
		}
	})
}
