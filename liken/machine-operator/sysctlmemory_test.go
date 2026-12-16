package main

// The kernel can store a value in a different form than the one
// written, and two sysctl names can write the same kernel variable.
// These tests fake such a kernel by replacing applySysctl.

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/liken-sh/liken/liken/machine"
)

// fakeKernel replaces applySysctl for one test. Each write stores the
// value that store returns. When also maps the written name to another
// name, the write stores the value under that name too.
func fakeKernel(t *testing.T, store func(name, value string) string, also map[string]string) {
	t.Helper()
	saved := applySysctl
	t.Cleanup(func() { applySysctl = saved })
	applySysctl = func(dir, name, value string) error {
		if err := os.WriteFile(sysctlFilePath(dir, name), []byte(store(name, value)+"\n"), 0o644); err != nil {
			return err
		}
		if other, ok := also[name]; ok {
			return os.WriteFile(sysctlFilePath(dir, other), []byte(store(other, value)+"\n"), 0o644)
		}
		return nil
	}
}

func sysctlFilePath(dir, name string) string {
	return filepath.Join(dir, sysctlFile(name))
}

// fakeSysctls writes each parameter into a fake /proc/sys.
func fakeSysctls(t testing.TB, values map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, value := range values {
		path := sysctlFilePath(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("creating the fake parameter directory: %v", err)
		}
		if err := os.WriteFile(path, []byte(value+"\n"), 0o644); err != nil {
			t.Fatalf("writing the fake parameter %s: %v", name, err)
		}
	}
	return dir
}

func BenchmarkSettledSysctlCheck(b *testing.B) {
	dir := fakeSysctls(b, machine.OSSysctls)
	check := sysctlCheck{applied: machine.OSSysctls}
	b.ReportAllocs()
	for b.Loop() {
		if check.drifted(dir) {
			b.Fatal("unchanged parameters reported drift")
		}
	}
}

func BenchmarkApplySettledSysctls(b *testing.B) {
	dir := fakeSysctls(b, machine.OSSysctls)
	mem := newSysctlMemory()
	b.ReportAllocs()
	for b.Loop() {
		observed, _, err, _ := applySysctls(dir, machine.OSSysctls, nil, &passOutcome{}, mem)
		if err != nil || len(observed) != len(machine.OSSysctls) {
			b.Fatalf("observed %d defaults with error %v", len(observed), err)
		}
	}
}

func TestApplySysctlsReadsASettledParameterOnce(t *testing.T) {
	const name = "vm.swappiness"
	defaults := map[string]string{name: "10"}
	dir := fakeSysctls(t, defaults)
	fd, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	// Watching closes too keeps inotify from merging consecutive opens.
	if _, err := unix.InotifyAddWatch(fd, sysctlFilePath(dir, name), unix.IN_OPEN|unix.IN_CLOSE_NOWRITE); err != nil {
		t.Fatal(err)
	}

	observed, _, defaultsErr, _ := applySysctls(dir, defaults, nil, &passOutcome{}, newSysctlMemory())
	if defaultsErr != nil || observed[name] != "10" {
		t.Fatalf("observed %v with error %v, want %s = 10", observed, defaultsErr, name)
	}
	var events [4 * unix.SizeofInotifyEvent]byte
	n, err := unix.Read(fd, events[:])
	if err != nil {
		t.Fatal(err)
	}
	if n != 2*unix.SizeofInotifyEvent {
		t.Errorf("got %d events for %s, want one open and one close", n/unix.SizeofInotifyEvent, name)
	}
}

func TestAnExactSysctlMatchAllocatesNothing(t *testing.T) {
	got := testing.AllocsPerRun(100, func() {
		sameSysctlValue("1024\t65535", "1024\t65535")
	})
	if got != 0 {
		t.Errorf("comparing an unchanged sysctl allocated %v times, want none", got)
	}
}

// sysctlMemory records the value that the kernel stored after the
// last write, so the next pass writes nothing and a backstop pass
// reports no repair. Without it, each pass writes the value again.
func TestAValueTheKernelStoresInAnotherFormIsWrittenOnce(t *testing.T) {
	cases := []struct {
		name   string
		mem    *sysctlMemory
		writes int
	}{
		{"with the memory", newSysctlMemory(), 0},
		{"with no memory", nil, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := fakeSysctls(t, map[string]string{"kernel.test_value": "0"})
			fakeKernel(t, func(_, value string) string { return strings.ReplaceAll(value, "0x10", "16") }, nil)
			desired := map[string]string{"kernel.test_value": "0x10"}
			applySysctls(dir, nil, desired, &passOutcome{}, c.mem)

			second := &passOutcome{}
			observed, _, _, _ := applySysctls(dir, nil, desired, second, c.mem)

			if len(second.writes) != c.writes || observed["kernel.test_value"] != "16" {
				t.Errorf("the second pass wrote %q and reports %q, want %d writes and 16", second.writes, observed["kernel.test_value"], c.writes)
			}
		})
	}
}

func TestSysctlDriftBackToAnEarlierKernelLimitIsRepaired(t *testing.T) {
	const name = "vm.nr_hugepages"
	dir := fakeSysctls(t, map[string]string{name: "0"})
	mem := newSysctlMemory()
	desired := map[string]string{name: "10"}
	available := "5"
	fakeKernel(t, func(_, _ string) string { return available }, nil)
	applySysctls(dir, nil, desired, nil, mem)

	// The kernel can now allocate all ten pages. Another writer
	// reaches the requested value before the next pass.
	available = "10"
	fakeSysctlsAt(t, dir, desired)
	applySysctls(dir, nil, desired, nil, mem)
	fakeSysctlsAt(t, dir, map[string]string{name: "5"})

	observed, _, _, err := applySysctls(dir, nil, desired, nil, mem)
	if err != nil || observed[name] != "10" {
		t.Errorf("repairing %s reported %q with error %v, want 10", name, observed[name], err)
	}
}

func TestReturningToAnEarlierSysctlValueRestoresIt(t *testing.T) {
	const name = "vm.swappiness"
	cases := []struct {
		name     string
		defaults map[string]string
	}{
		{"no other write", nil},
		{"another write", map[string]string{"vm.max_map_count": "262144"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := fakeSysctls(t, map[string]string{name: "0", "vm.max_map_count": "65530"})
			mem := newSysctlMemory()
			original := map[string]string{name: "10"}
			applySysctls(dir, nil, original, nil, mem)

			// Another writer has already applied the new spec.
			changed := map[string]string{name: "20"}
			fakeSysctlsAt(t, dir, changed)
			applySysctls(dir, c.defaults, changed, nil, mem)

			observed, _, _, err := applySysctls(dir, nil, original, nil, mem)
			if err != nil || observed[name] != "10" {
				t.Errorf("restoring %s reported %q with error %v, want 10", name, observed[name], err)
			}
		})
	}
}

// A parameter in the spec can write the same kernel variable as a
// default, as net.ipv4.conf.all.forwarding and net.ipv4.ip_forward do.
// After one pass, the check finds no drift and the next pass writes
// nothing, so the two writes do not repeat on every check.
func TestTwoNamesForOneSwitchSettleAfterOnePass(t *testing.T) {
	dir := fakeSysctls(t, map[string]string{"net.ipv4.ip_forward": "0", "net.ipv4.conf.all.forwarding": "1"})
	fakeKernel(t, func(_, value string) string { return value }, map[string]string{"net.ipv4.conf.all.forwarding": "net.ipv4.ip_forward"})
	defaults := map[string]string{"net.ipv4.ip_forward": "1"}
	desired := map[string]string{"net.ipv4.conf.all.forwarding": "0"}
	mem := newSysctlMemory()

	observed, _, _, _ := applySysctls(dir, defaults, desired, &passOutcome{}, mem)
	check := sysctlCheck{applied: observed}
	second := &passOutcome{}
	applySysctls(dir, defaults, desired, second, mem)

	if observed["net.ipv4.ip_forward"] != "0" || check.drifted(dir) || len(second.writes) != 0 {
		t.Errorf("ip_forward reads %q, the check drifted = %v, and the second pass wrote %q; want 0, false, nothing",
			observed["net.ipv4.ip_forward"], check.drifted(dir), second.writes)
	}
}

func TestApplySysctlsReadsBackEarlierValuesEvenWhenAWriteFails(t *testing.T) {
	const forwarding = "net.ipv4.conf.all.forwarding"
	const ipForward = "net.ipv4.ip_forward"
	// The fake kernel changes both names before reporting a failure.
	fakeKernel(t, func(_, value string) string { return value }, map[string]string{ipForward: forwarding})
	write := applySysctl
	failure := errors.New("write failed")
	applySysctl = func(dir, name, value string) error {
		if err := write(dir, name, value); err != nil {
			return err
		}
		return failure
	}

	defaults := map[string]string{forwarding: "1", ipForward: "0"}
	cases := []struct {
		name string
		spec map[string]string
	}{
		{"default", nil},
		{"spec", map[string]string{ipForward: "0"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := fakeSysctls(t, map[string]string{forwarding: "1", ipForward: "1"})

			observed, _, defaultsErr, specErr := applySysctls(dir, defaults, c.spec, nil, nil)
			if !errors.Is(errors.Join(defaultsErr, specErr), failure) || observed[forwarding] != "0" {
				t.Errorf("got %v with errors %v, %v, want forwarding 0 and the write failure", observed, defaultsErr, specErr)
			}
		})
	}
}

func TestAWriteOnlyParameterIsWrittenOncePerValue(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a file of mode 0200")
	}
	dir := fakeSysctls(t, map[string]string{"vm.drop_caches": "0"})
	path := sysctlFilePath(dir, "vm.drop_caches")
	if err := os.Chmod(path, 0o200); err != nil {
		t.Fatalf("setting the mode of vm.drop_caches: %v", err)
	}
	mem := newSysctlMemory()
	first, second, third := &passOutcome{}, &passOutcome{}, &passOutcome{}

	applySysctls(dir, nil, map[string]string{"vm.drop_caches": "3"}, first, mem)
	// A refused change leaves the last successful write in effect.
	// Reverting the spec must not drop the caches a second time.
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := applySysctls(dir, nil, map[string]string{"vm.drop_caches": "2"}, nil, mem); err == nil {
		t.Fatal("the kernel accepted a write to a protected parameter")
	}
	if err := os.Chmod(path, 0o200); err != nil {
		t.Fatal(err)
	}
	applySysctls(dir, nil, map[string]string{"vm.drop_caches": "3"}, second, mem)
	applySysctls(dir, nil, map[string]string{"vm.drop_caches": "1"}, third, mem)

	if len(first.writes) != 1 || len(second.writes) != 0 || len(third.writes) != 1 {
		t.Errorf("the passes wrote %d, %d, and %d times, want 1, 0, and 1", len(first.writes), len(second.writes), len(third.writes))
	}
}

// A spec name with slashes overrides the default with dots, because
// both name the same file.
func TestASlashSpellingOverridesTheDottedDefault(t *testing.T) {
	kept := withoutKeys(map[string]string{"net.ipv4.ip_forward": "1", "vm.swappiness": "10"},
		map[string]string{"net/ipv4/ip_forward": "0"})

	if got := slices.Sorted(func(yield func(string) bool) {
		for name := range kept {
			if !yield(name) {
				return
			}
		}
	}); !slices.Equal(got, []string{"vm.swappiness"}) {
		t.Errorf("the defaults kept %q, want only vm.swappiness", got)
	}
}

// A parameter whose file does not exist yet, such as one under a
// network interface that has not appeared, makes the check report
// drift when the file appears.
func TestTheCheckRunsAPassWhenAMissingParameterAppears(t *testing.T) {
	dir := fakeSysctls(t, nil)
	_, missing, _, _ := applySysctls(dir, nil, map[string]string{"net.ipv4.conf.wg0.forwarding": "1"}, &passOutcome{}, newSysctlMemory())
	check := sysctlCheck{applied: map[string]string{}, missing: missing}
	before := check.drifted(dir)

	fakeSysctlsAt(t, dir, map[string]string{"net.ipv4.conf.wg0.forwarding": "0"})

	if before || !check.drifted(dir) {
		t.Errorf("the check drifted %v before the file existed and %v after, want false and true", before, check.drifted(dir))
	}
}

func fakeSysctlsAt(t *testing.T, dir string, values map[string]string) {
	t.Helper()
	for name, value := range values {
		path := sysctlFilePath(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("creating the fake parameter directory: %v", err)
		}
		if err := os.WriteFile(path, []byte(value+"\n"), 0o644); err != nil {
			t.Fatalf("writing the fake parameter %s: %v", name, err)
		}
	}
}
