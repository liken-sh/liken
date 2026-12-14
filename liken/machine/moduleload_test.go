package machine

import (
	"testing"
	"time"
)

func TestModuleLoadAppliesOnlyToItsBootAndRequest(t *testing.T) {
	tree := FactsTree{Dir: t.TempDir()}
	now := time.Now()
	boot := BootStatus{Time: &now}
	for _, outcome := range []ModuleLoadOutcome{ModuleLoadPending, ModuleLoadWriteFailed, ModuleLoadIncomplete, ModuleLoadRefused, ModuleLoadSuperseded} {
		t.Run(string(outcome), func(t *testing.T) {
			want := ModuleLoad{BootID: BootID(boot), RequestedHash: "requested", ObservedHash: "observed", Outcome: outcome}
			if err := tree.WriteModuleLoad(want); err != nil {
				t.Fatal(err)
			}
			got, err := tree.ReadModuleLoad()
			if err != nil || got == nil || *got != want {
				t.Fatalf("read %v, %v, want %v", got, err, want)
			}
			if !got.Matches(boot, "requested") || got.Matches(boot, "other") || got.Matches(BootStatus{}, "requested") {
				t.Errorf("load %v must match only its own boot and intent", got)
			}
			if got.Pending(boot, "requested") != (outcome == ModuleLoadPending || outcome == ModuleLoadWriteFailed) {
				t.Errorf("unexpected pending state for %s", outcome)
			}
		})
	}
	if err := tree.ClearModuleLoad(); err != nil {
		t.Fatal(err)
	}
	got, err := tree.ReadModuleLoad()
	if err != nil || got != nil || got.Pending(boot, "requested") {
		t.Errorf("after success read %v, %v, want no load", got, err)
	}
}
