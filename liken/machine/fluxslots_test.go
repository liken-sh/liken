package machine

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFluxSlotChecksTheReleaseDocument(t *testing.T) {
	document := "kind: Release\nmetadata:\n  name: 2026.12.15-001\n%sartifacts:\n- name: vmlinuz\n  sha256: " + strings.Repeat("ab", 32) + "\n"
	annotated := "  annotations:\n    liken.sh/flux-sync-protocol: %q\n"
	current := fmt.Sprintf(document, fmt.Sprintf(annotated, "1"))
	for _, tc := range []struct {
		name, raw, digest string
	}{
		{"current", current, fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(current)))},
		{"legacy", fmt.Sprintf(document, ""), ""},
		{"unknown", fmt.Sprintf(document, fmt.Sprintf(annotated, "2")), ""},
		{"malformed", current + "unknown: 1\n", ""},
		{"partial", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "release.yaml"), []byte(tc.raw), 0644); err != nil {
				t.Fatal(err)
			}
			r, digest, err := ReadFluxSlot(dir)
			if digest != tc.digest || (err == nil) != (tc.digest != "") || (r == nil) != (tc.digest == "") {
				t.Fatalf("slot reports release %+v, digest %q, err %v; want digest %q", r, digest, err, tc.digest)
			}
		})
	}
}
