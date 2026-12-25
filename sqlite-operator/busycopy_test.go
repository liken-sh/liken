package main

import (
	"net"
	"path/filepath"
	"testing"
)

// TestProgramsThatComeAndGoWhileACopyIsBusy has a copy that takes no request for
// a while. Programs connect, ask, and leave, and nothing of them stays.
func TestProgramsThatComeAndGoWhileACopyIsBusy(t *testing.T) {
	w := newWorld(t, "a-keeper", "b-keeper")
	a := w.nodes["a-keeper"]
	a.start().use()
	w.nodes["b-keeper"].start().use()
	seq := a.set("one", 1)
	agent := a.agent.Load()
	agent.mu.Lock()
	d := agent.databases[mustUID(databaseUID)]
	agent.mu.Unlock()

	busy, release := make(chan bool), make(chan bool)
	a.ask(func(*live) error { close(busy); <-release; return nil })
	<-busy
	stays := a.notify()
	stays.wait(seq)
	for range 1000 {
		conn, err := net.Dial("unix", filepath.Join(a.copyDir(), notifySocket))
		check(t, err)
		_, err = conn.Write([]byte(`{"catchUp":{}}` + "\n"))
		check(t, err)
		check(t, conn.Close())
	}
	eventually(t, "the programs are gone", func() bool {
		d.hub.mu.Lock()
		defer d.hub.mu.Unlock()
		return len(d.hub.clients) == 1 && len(d.hub.due) <= 1
	})
	d.box.mu.Lock()
	equal(t, len(d.box.asks), 0)
	d.box.mu.Unlock()
	close(release)
	stays.isDurable()
}
