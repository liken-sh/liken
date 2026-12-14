package machine

import "testing"

func TestOnlyOneOutcomeWinsANetworkTrial(t *testing.T) {
	for _, reason := range []string{"", "deadline"} {
		t.Run("first "+reason, func(t *testing.T) {
			s := MachineManifests(t.TempDir())
			edit := []byte("edit")
			hash := ManifestHash(edit)
			if err := s.WriteProven([]byte("kind: Machine\nmetadata: {name: node-1}\n")); err != nil {
				t.Fatal(err)
			}
			if err := s.WriteStaged(edit); err != nil {
				t.Fatal(err)
			}
			if err := s.BeginNetworkTrial(edit); err != nil {
				t.Fatal(err)
			}
			if won, err := s.ResolveNetworkTrial("different", reason); err != nil || won {
				t.Fatalf("wrong boot: %t %v", won, err)
			}
			if won, err := s.ResolveNetworkTrial(hash, reason); err != nil || !won {
				t.Fatalf("first: %t %v", won, err)
			}
			if won, err := s.ResolveNetworkTrial(hash, "deadline"); err != nil || won {
				t.Fatalf("late timeout: %t %v", won, err)
			}
			if won, err := s.ResolveNetworkTrial(hash, ""); err != nil || won {
				t.Fatalf("late proof: %t %v", won, err)
			}
			raw, err := s.LoadProven()
			if err != nil || string(raw) != map[string]string{"": "edit", "deadline": "kind: Machine\nmetadata: {name: node-1}\n"}[reason] {
				t.Fatalf("proven=%q %v", raw, err)
			}
		})
	}
}

func TestNetworkTrialRequiresTheSelectedBytes(t *testing.T) {
	s := MachineManifests(t.TempDir())
	if err := s.WriteStaged([]byte("replacement")); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginNetworkTrial([]byte("selected")); err == nil {
		t.Fatal("tried a replacement manifest")
	}
	if got, err := s.LoadStaged(); err != nil || string(got) != "replacement" {
		t.Fatalf("staged %q, %v", got, err)
	}
}

func TestNetworkTimeoutNeedsAReadableFallback(t *testing.T) {
	for _, tc := range []struct {
		name     string
		previous []byte
	}{
		{"missing", nil}, {"damaged", []byte("kind: [")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := MachineManifests(t.TempDir())
			if tc.previous != nil {
				if err := store.WriteProven(tc.previous); err != nil {
					t.Fatal(err)
				}
			}
			edit := []byte("trial")
			if err := store.WriteStaged(edit); err != nil {
				t.Fatal(err)
			}
			if err := store.BeginNetworkTrial(edit); err != nil {
				t.Fatal(err)
			}
			if won, err := store.ResolveNetworkTrial(ManifestHash(edit), "deadline"); err == nil || won {
				t.Fatalf("reset permitted=%v, error=%v", won, err)
			}
			if attempted, err := store.LoadAttempted(); err != nil || attempted != ManifestHash(edit) {
				t.Fatalf("attempted %q, %v", attempted, err)
			}
		})
	}
}

func TestNetworkTrialDoesNotPromoteChangedBytes(t *testing.T) {
	store := MachineManifests(t.TempDir())
	if ok, err := store.ResolveNetworkTrial("missing", ""); err == nil || ok {
		t.Fatalf("absent store returned %t,%v", ok, err)
	}
	edit := []byte("selected")
	if err := store.WriteStaged(edit); err != nil {
		t.Fatal(err)
	}
	if err := store.BeginNetworkTrial(edit); err != nil {
		t.Fatal(err)
	}
	if err := store.ClearRejection(); err != nil {
		t.Fatal(err)
	}
	if ok, err := store.ResolveNetworkTrial(ManifestHash(edit), ""); err != nil || ok {
		t.Fatalf("promoted missing bytes: %t %v", ok, err)
	}
	if raw, err := store.LoadProven(); err != nil || raw != nil {
		t.Fatalf("proven=%q %v", raw, err)
	}
}
