package main

import (
	"fmt"
	"strings"

	"github.com/liken-sh/liken/liken/machine"
)

type loadProof struct {
	result  machine.ModuleLoad
	writes  []func() error
	message string
}

func (l *moduleLoader) prepareProof(store machine.ManifestStore, raw []byte, result machine.ModuleLoad, changes, remaining machine.HostChanges) *loadProof {
	p := &loadProof{
		result: result,
		writes: []func() error{
			func() error { return l.tree.WriteBootModules(l.boot.Modules) },
			func() error { return l.tree.WriteBootModuleParameters(l.boot.ModuleParameters) },
			func() error { return l.tree.WriteBootSerio(l.boot.Serio) },
			func() error { return l.tree.WriteModules(l.statuses) },
		},
	}
	if remaining.Kind != machine.HostUnchanged && remaining.Kind != machine.HostNextBoot {
		p.result.Outcome = machine.ModuleLoadIncomplete
		p.message = strings.Join(remaining.Differences, "; ")
		p.writes = append(p.writes, func() error { return l.tree.WriteModuleLoad(p.result) })
		return p
	}

	// The operator may have replaced staged.yaml while finit_module
	// ran. A rename, even after rechecking the hash, could promote
	// that replacement. Prove the bytes we parsed and leave the stage
	// for the operator to reconcile.
	p.message = appliedInPlace(changes.AddedModules, changes.AddedSerio)
	p.writes = append(p.writes,
		func() error { return store.WriteProven(raw) },
		func() error { return l.tree.WriteBootManifest(machine.ManifestSourceProven, result.RequestedHash) },
		l.tree.ClearModuleLoad,
	)
	return p
}

func (l *moduleLoader) finish() error {
	p := l.proof
	for len(p.writes) > 0 {
		if err := p.writes[0](); err != nil {
			failure := p.result
			failure.Outcome = machine.ModuleLoadWriteFailed
			l.tree.WriteModuleLoad(failure)
			return fmt.Errorf("recording the live load of %.12s: %w", failure.RequestedHash, err)
		}
		p.writes = p.writes[1:]
	}
	l.proof = nil
	hash := p.result.RequestedHash
	if p.result.Outcome == machine.ModuleLoadIncomplete {
		// The operator will re-evaluate the remaining drift. Back off
		// before taking another request for a driver that failed.
		l.request = nil
		return fmt.Errorf("live load of %.12s incomplete: %s", hash, p.message)
	}
	l.boot.ManifestSource = machine.ManifestSourceProven
	l.boot.ManifestHash = hash
	fmt.Printf("liken: spec %.12s applied in place without a reboot: %s\n", hash, p.message)
	return nil
}
