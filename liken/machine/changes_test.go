package machine

import (
	"slices"
	"testing"
)

func TestHostChanges(t *testing.T) {
	serial := SerioAttachment{Protocol: "pulse8-cec", USB: SerioUSB{Vendor: "2548", Product: "1002"}}
	network := driftLabNetwork()
	boot := BootStatus{
		ManifestSource: ManifestSourceProven,
		Storage:        driftLabStorage(), Network: &network,
		Modules: []string{"loop", "zram"}, Serio: []SerioAttachment{serial},
	}
	for _, tc := range []struct {
		name              string
		edit              func(*MachineSpec)
		alone, withDriver HostChange
	}{
		{"no edit", func(*MachineSpec) {}, HostUnchanged, HostLiveLoad},
		{"storage", func(s *MachineSpec) { s.Storage.PodStorage.Size = "3Gi" }, HostReboot, HostReboot},
		{"network", func(s *MachineSpec) { s.Network.Interfaces[0].Address = "10.0.0.3/24" }, HostReboot, HostReboot},
		{"limit", func(s *MachineSpec) { s.Rlimits = map[string]string{"nofile": "4096"} }, HostReboot, HostReboot},
		{"parameter", func(s *MachineSpec) { s.ModuleParameters = map[string]string{"loop.max_part": "8"} }, HostReboot, HostReboot},
		{"removed module", func(s *MachineSpec) { s.Modules = s.Modules[:1] }, HostReboot, HostReboot},
		{"removed attachment", func(s *MachineSpec) { s.Serio = nil }, HostReboot, HostReboot},
		{"added attachment", func(s *MachineSpec) { s.Serio = append(s.Serio, SerioAttachment{Protocol: "rainshadow-cec"}) }, HostLiveLoad, HostLiveLoad},
		{"order", func(s *MachineSpec) { slices.Reverse(s.Modules) }, HostNextBoot, HostLiveLoad},
		{"operator settings", func(s *MachineSpec) {
			s.Sysctls = map[string]string{"vm.overcommit_memory": "1"}
			s.NodeLabels = map[string]string{"gpu": "true"}
			s.NodeTaints = []NodeTaint{{Key: "gpu"}}
			s.Disks = []DiskSettings{{}}
			s.RebootPolicy = RebootAuto
			s.Network.HostEntries = []HostEntry{{Address: "192.0.2.1", Names: []string{"test"}}}
		}, HostUnchanged, HostLiveLoad},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := MachineSpec{Storage: driftLabStorage(), Network: driftLabNetwork(), Modules: slices.Clone(boot.Modules), Serio: slices.Clone(boot.Serio)}
			tc.edit(&want)
			if got := CompareHost(want, boot); got.Kind != tc.alone {
				t.Errorf("edit alone gave %+v, want %v", got, tc.alone)
			}
			want.Modules = append(want.Modules, "zebra")
			if got := CompareHost(want, boot); got.Kind != tc.withDriver {
				t.Errorf("edit with a driver gave %+v, want %v", got, tc.withDriver)
			}
		})
	}
}

func TestHostChangesKeepDeclarationOrder(t *testing.T) {
	spec := MachineSpec{
		Modules:          []string{"zebra", "loop", "aardvark"},
		ModuleParameters: map[string]string{"zebra.mode": "3"},
		Serio:            []SerioAttachment{{Protocol: "rainshadow-cec"}, {Protocol: "pulse8-cec"}},
	}
	boot := BootStatus{ManifestSource: ManifestSourceProven, Network: &NetworkSpec{}, Modules: []string{"loop"}}
	got := CompareHost(spec, boot)
	if got.Kind != HostLiveLoad || !slices.Equal(got.AddedModules, []string{"zebra", "aardvark"}) || !slices.Equal(got.AddedSerio, spec.Serio) {
		t.Errorf("changes are %+v, want only the additions in declaration order", got)
	}
}

func TestHostChangesRequireBootEvidence(t *testing.T) {
	for _, boot := range []BootStatus{{Network: &NetworkSpec{}}, {ManifestSource: ManifestSourceProven}} {
		got := CompareHost(MachineSpec{Modules: []string{"zebra"}}, boot)
		if got.Kind != HostUnknown {
			t.Errorf("missing facts gave %+v, want no decision", got)
		}
	}
}
