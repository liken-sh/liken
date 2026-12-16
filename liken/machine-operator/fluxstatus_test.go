package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/liken/kubernetes"
	"github.com/liken-sh/liken/liken/machine"
)

func TestAnOldMachineSchemaPrunesFluxProofOnlyOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		isolatePass(t)
		var clock machine.TimeStatus
		var writes atomic.Int32
		var upgraded atomic.Bool
		server := newPassAPI()
		client, watcher := passClients(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPut && r.URL.Path == kubernetes.MachinesPath+"/node-1/status" {
				writes.Add(1)
				if !upgraded.Load() {
					var m machine.Machine
					if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
						t.Error(err)
						return
					}
					m.Status.FluxSyncTransfer = nil
					raw, err := json.Marshal(m)
					if err != nil {
						t.Error(err)
						return
					}
					r.Body = io.NopCloser(bytes.NewReader(raw))
				}
			}
			server.ServeHTTP(w, r)
		}))
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		r := watchThisMachine(ctx, watcher, client, "node-1", "lab", func() {}, func(string) {})
		awaitCopies(t, r)
		report := func(problem string) {
			t.Helper()
			m, err := r.machine("node-1")
			if err != nil {
				t.Fatal(err)
			}
			before, err := json.Marshal(m.Status)
			if err != nil {
				t.Fatal(err)
			}
			next := m.Status
			next.Time = clock
			next.ObservedGeneration = m.Metadata.Generation
			next.FluxSyncTransfer = &machine.FluxSyncTransferStatus{Protocol: "1", Problem: problem}
			if err := publishOwnStatus(r, m, &next, before, inventoryErrors{}); err != nil {
				t.Fatal(err)
			}
			awaitEcho(t, server, r)
		}
		report("missing slot B")
		report("missing slot B")
		report("missing slot B")
		if got := writes.Load(); got != 1 {
			t.Errorf("wrote pruned proof %d times", got)
		}
		clock = machine.TimeStatus{State: machine.TimeFreeRunning}
		if err := factsTree.WriteTime(clock); err != nil {
			t.Fatal(err)
		}
		m, err := r.machine("node-1")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := reportClock(r, m, nil); err != nil {
			t.Fatal(err)
		}
		awaitEcho(t, server, r)
		report("missing slot B")
		report("missing slot B")
		if got := writes.Load(); got != 2 {
			t.Errorf("a clock change and two full passes took %d extra writes, want one", got-1)
		}
		upgraded.Store(true)
		report("")
		report("")
		stored, err := r.machine("node-1")
		if err != nil || stored.Status.FluxSyncTransfer == nil || writes.Load() != 3 {
			t.Errorf("lost proof after upgrade: %v, writes %d", err, writes.Load())
		}
	})
}
