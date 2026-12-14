package main

import (
	"context"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/liken-sh/liken/liken/machine"
)

// The machine plane restarts the loader with backoff on a failure.
// Keep the request until it has a result. After the kernel changes,
// only the writes in proof may run again.
type moduleLoader struct {
	tree     machine.FactsTree
	boot     machine.BootStatus
	serio    *serioRegistry
	statuses []machine.ModuleStatus
	request  *machine.ModulesIntent
	proof    *loadProof
}

func (l *moduleLoader) run(ctx context.Context, requests <-chan machine.ModulesIntent, store machine.ManifestStore, moduleBase string) error {
	for ctx.Err() == nil {
		if l.request == nil {
			select {
			case <-ctx.Done():
				return nil
			case intent := <-requests:
				l.request = &intent
			}
		}
		if err := l.apply(*l.request, store, moduleBase); err != nil {
			return err
		}
		l.request = nil
	}
	return nil
}

func (l *moduleLoader) apply(intent machine.ModulesIntent, store machine.ManifestStore, moduleBase string) error {
	if l.proof != nil {
		return l.finish()
	}
	result := machine.ModuleLoad{RequestedHash: intent.ManifestHash, BootID: machine.BootID(l.boot)}
	if result.RequestedHash == "" || result.BootID == "" {
		fmt.Fprintln(os.Stderr, "liken: modules: a live load needs the requested hash and the boot ID")
		return nil
	}
	raw, err := store.LoadStaged()
	if err != nil {
		return fmt.Errorf("reading the staged Machine: %w", err)
	}
	if raw != nil {
		result.ObservedHash = machine.ManifestHash(raw)
	}
	if result.RequestedHash != result.ObservedHash {
		result.Outcome = machine.ModuleLoadSuperseded
		return l.tree.WriteModuleLoad(result)
	}
	doc, err := machine.Parse(raw)
	if err != nil {
		fmt.Fprintf(os.Stderr, "liken: modules: parsing the staged spec %.12s: %v\n", result.RequestedHash, err)
		result.Outcome = machine.ModuleLoadRefused
		return l.tree.WriteModuleLoad(result)
	}
	changes := machine.CompareHost(doc.Spec, l.boot)
	if changes.Kind != machine.HostLiveLoad {
		if l.boot.ManifestHash == result.RequestedHash && (changes.Kind == machine.HostUnchanged || changes.Kind == machine.HostNextBoot) {
			return nil
		}
		fmt.Printf("liken: modules: refusing a live load of %.12s: %s\n", result.RequestedHash, strings.Join(changes.Differences, "; "))
		result.Outcome = machine.ModuleLoadRefused
		return l.tree.WriteModuleLoad(result)
	}

	// The operator can see new module facts before proof finishes.
	// Mark the load pending before the first change so it leaves the
	// stage in place, including after a pod replacement.
	result.Outcome = machine.ModuleLoadPending
	if err := l.tree.WriteModuleLoad(result); err != nil {
		return err
	}
	l.load(moduleBase, changes, doc.Spec.ModuleParameters)
	remaining := machine.CompareHost(doc.Spec, l.boot)
	l.proof = l.prepareProof(store, raw, result, changes, remaining)
	return l.finish()
}

func (l *moduleLoader) load(base string, changes machine.HostChanges, parameters map[string]string) {
	outcomes := loadDeclaredModulesFrom(base, changes.AddedModules, parameters)
	l.statuses = mergeModuleStatuses(l.statuses, outcomes)
	// A retry must skip the drivers that loaded and keep their
	// parameters. A builtin or a resident driver ignored the string,
	// so its requested parameters must still show up as drift.
	delivered := usableModuleParameters(parameters)
	effective := maps.Clone(l.boot.ModuleParameters)
	if effective == nil {
		effective = make(map[string]string)
	}
	for _, outcome := range outcomes {
		switch outcome.State {
		case machine.ModuleLoaded, machine.ModuleBuiltin:
			l.boot.Modules = append(l.boot.Modules, outcome.Name)
		}
		if outcome.State != machine.ModuleLoaded || outcome.AlreadyResident {
			continue
		}
		for _, parameter := range machine.ModuleParameterNames(outcome.Name, delivered) {
			key := outcome.Name + "." + parameter
			effective[key] = delivered[key]
		}
	}
	l.boot.ModuleParameters = effective

	if len(changes.AddedSerio) != 0 {
		l.boot.Serio = slices.Concat(l.boot.Serio, changes.AddedSerio)
		l.serio.declare(l.boot.Serio)
	}
}

func appliedInPlace(loaded []string, attached []machine.SerioAttachment) string {
	var parts []string
	if len(loaded) != 0 {
		parts = append(parts, strings.Join(loaded, ", ")+" loaded")
	}
	for _, a := range attached {
		parts = append(parts, a.String()+" declared for attachment")
	}
	if len(parts) == 0 {
		return "nothing to load"
	}
	return strings.Join(parts, "; ")
}

// mergeModuleStatuses adds the outcomes of a load to the published
// module statuses. An outcome replaces the status of the same module.
// The result is sorted by name, so the published facts keep their
// order between writes.
func mergeModuleStatuses(published, outcomes []machine.ModuleStatus) []machine.ModuleStatus {
	byName := map[string]machine.ModuleStatus{}
	for _, s := range published {
		byName[s.Name] = s
	}
	for _, s := range outcomes {
		byName[s.Name] = s
	}
	names := slices.Sorted(maps.Keys(byName))
	merged := make([]machine.ModuleStatus, 0, len(names))
	for _, name := range names {
		merged = append(merged, byName[name])
	}
	return merged
}
