package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestMain lets the test binary act as the operator's binary when a test
// installs and runs it, so that main's own dispatch runs. A main that
// didn't know the argument would start the operator, which exits with an
// error without NODE_NAME.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == allowRealtimeMode {
		_ = os.Unsetenv("NODE_NAME")
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestTheOperatorsOwnBinaryIsTheHook(t *testing.T) {
	pluginDirectory(t, "")

	hooks := installHookProgram(t.Context(), runningProgram).realtimeHooks("the test")

	if len(hooks) != 1 {
		t.Fatalf("the installed binary gives the hooks %+v, want one", hooks)
	}
	// The error of a process that has ended comes from the kernel, so it
	// shows that the binary makes the system call.
	command := exec.CommandContext(t.Context(), hooks[0].Path, hooks[0].Args[1:]...)
	command.Stdin = strings.NewReader(`{"pid": ` + strconv.Itoa(math.MaxInt32) + `}`)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("the hook ended with %v, want the exit code 0: %s", err, output)
	}
	if !strings.Contains(string(output), "no such process") {
		t.Errorf("the hook wrote %q, want the kernel's error", output)
	}
}

// pluginDirectory points the driver at a plugin directory that the test
// owns, and returns the path of a program in another directory to
// install from.
func pluginDirectory(t *testing.T, content string) string {
	t.Helper()
	original := draPluginDir
	draPluginDir = filepath.Join(t.TempDir(), "plugins", DriverName)
	t.Cleanup(func() { draPluginDir = original })
	program := filepath.Join(t.TempDir(), "audio-operator")
	writeProgram(t, program, content)
	return program
}

func writeProgram(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("writing the program: %v", err)
	}
}

// Programs that a test installs. The kernel refuses to run the damaged
// one, as it refuses a truncated binary.
const (
	release1  = "#!/bin/sh\n# release 1\n"
	release2  = "#!/bin/sh\n# release 2\n"
	damaged   = "release 1, cut off"
	exitsWith = "#!/bin/sh\nexit 1\n"
)

// install installs a program that must run.
func install(t *testing.T, program string) hookProgram {
	t.Helper()
	installed := installHookProgram(t.Context(), program)
	if installed.path != hookProgramPath() {
		t.Fatalf("the installed program is %+v, want %s", installed, hookProgramPath())
	}
	return installed
}

func openProgram(t *testing.T) *os.File {
	t.Helper()
	file, err := os.Open(hookProgramPath())
	if err != nil {
		t.Fatalf("opening the installed program: %v", err)
	}
	t.Cleanup(func() { _ = file.Close() })
	return file
}

func contentOf(t *testing.T, file *os.File) string {
	t.Helper()
	raw, err := io.ReadAll(file)
	if err != nil {
		t.Fatalf("reading %s: %v", file.Name(), err)
	}
	return string(raw)
}

func TestInstallWritesAnExecutableProgram(t *testing.T) {
	program := pluginDirectory(t, release1)
	// A copy that was killed leaves its temporary file behind.
	if err := os.MkdirAll(draPluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeProgram(t, hookProgramPath()+".tmp", "half of an earlier release that is longer")

	install(t, program)

	installed := openProgram(t)
	if got := contentOf(t, installed); got != release1 {
		t.Errorf("the installed program is %q, want %q", got, release1)
	}
	info, err := installed.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode(); got != 0o755 {
		t.Errorf("the mode is %v, want -rwxr-xr-x", got)
	}
	if left := specFiles(t, draPluginDir); !slices.Equal(left, []string{"audio-operator"}) {
		t.Errorf("the plugin directory has %v, want only the program", left)
	}
}

// A container that starts during an upgrade has the old file open, so
// the new program must be another file.
func TestAnUpgradeReplacesTheProgramAndLeavesTheOldFileWhole(t *testing.T) {
	program := pluginDirectory(t, release1)
	install(t, program)
	running := openProgram(t)

	writeProgram(t, program, release2)
	install(t, program)

	if got := contentOf(t, running); got != release1 {
		t.Errorf("the file that was open is now %q, want %q", got, release1)
	}
	if got := contentOf(t, openProgram(t)); got != release2 {
		t.Errorf("the installed program is %q, want %q", got, release2)
	}
}

func TestARestartKeepsTheUnchangedProgram(t *testing.T) {
	program := pluginDirectory(t, release1)
	install(t, program)
	before, err := openProgram(t).Stat()
	if err != nil {
		t.Fatal(err)
	}

	install(t, program)

	after, err := openProgram(t).Stat()
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) {
		t.Error("the restart replaced the program, want the same file")
	}
}

func TestARestartRepairsTheProgramsMode(t *testing.T) {
	program := pluginDirectory(t, release1)
	install(t, program)
	if err := os.Chmod(hookProgramPath(), 0o644); err != nil {
		t.Fatal(err)
	}

	install(t, program)
}

// blockCopies makes each copy fail, for every user, root included. The
// operator removes an empty directory at the temporary path as it would
// a partial copy, so the first copy after a call with full false fails
// and the second works.
func blockCopies(t *testing.T, full bool) {
	t.Helper()
	path := hookProgramPath() + ".tmp"
	if full {
		path = filepath.Join(path, "in-the-way")
	}
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestAFailedInstallKeepsTheEarlierProgram(t *testing.T) {
	program := pluginDirectory(t, release1)
	install(t, program)
	blockCopies(t, true)
	writeProgram(t, program, release2)

	install(t, program)

	if got := contentOf(t, openProgram(t)); got != release1 {
		t.Errorf("the installed program is %q, want %q", got, release1)
	}
}

func TestADamagedProgramIsInstalledAgain(t *testing.T) {
	program := pluginDirectory(t, release1)
	install(t, program)
	writeProgram(t, hookProgramPath(), damaged)
	blockCopies(t, false)

	install(t, program)

	if got := contentOf(t, openProgram(t)); got != release1 {
		t.Errorf("the installed program is %q, want %q", got, release1)
	}
}

func TestAProgramThatDoesNotRunGivesNoHook(t *testing.T) {
	cases := []struct {
		name    string
		program string
		earlier string
		blocked bool
	}{
		{name: "the new copy", program: damaged, earlier: release1},
		{name: "a program that ends with an error", program: exitsWith, earlier: release1},
		{name: "a damaged earlier copy that can't be replaced", program: release1, earlier: damaged, blocked: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			program := pluginDirectory(t, release1)
			install(t, program)
			writeProgram(t, hookProgramPath(), c.earlier)
			writeProgram(t, program, c.program)
			if c.blocked {
				blockCopies(t, true)
			}

			installed := installHookProgram(t.Context(), program)

			if hooks := installed.realtimeHooks("the test"); len(hooks) != 0 {
				t.Errorf("hooks = %+v, want none", hooks)
			}
		})
	}
}

// A program that hangs must not keep the operator from serving. The test
// cancels the context, which ends the program as the timeout does, once
// the program has said that it runs.
func TestAProgramThatHangsIsEnded(t *testing.T) {
	started := processFIFO(t, "STARTED")
	program := pluginDirectory(t, "#!/bin/sh\necho started > \"$STARTED\"\nexec sleep 600\n")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	installed := make(chan hookProgram, 1)
	go func() { installed <- installHookProgram(ctx, program) }()
	if _, err := started.Read(make([]byte, 1)); err != nil {
		t.Fatalf("waiting for the program to start: %v", err)
	}

	cancel()

	if got := <-installed; got.path != "" {
		t.Errorf("the installed program is %+v, want none", got)
	}
}

// The runtime runs the hook on the machine, and the operator writes the
// program in its pod, so both must see it at one path.
func TestThePodSeesThePluginDirectoryAtItsPathOnTheMachine(t *testing.T) {
	pod := daemonSetIn(t, "deploy/operator.yaml").Spec.Template.Spec
	mounts := map[string]string{}
	for _, container := range pod.Containers {
		for _, mount := range container.VolumeMounts {
			mounts[mount.Name] = mount.MountPath
		}
	}
	var paths []string
	for _, volume := range pod.Volumes {
		if volume.HostPath != nil && volume.HostPath.Path == draPluginDir {
			paths = append(paths, mounts[volume.Name])
		}
	}
	if !slices.Equal(paths, []string{draPluginDir}) {
		t.Errorf("the pod mounts %s at %v, want the same path", draPluginDir, paths)
	}
}

// twoOutputs is a claim for the HDMI output and the analog jack.
func twoOutputs(config string) string {
	return fmt.Sprintf(`{
	  "metadata": {"name": "kitchen", "namespace": "media", "uid": "claim-1"},
	  "status": {"allocation": {"devices": {
	    "results": [
	      {"request": "hdmi", "driver": "audio.liken.sh", "pool": "liken-1", "device": %q},
	      {"request": "analog", "driver": "audio.liken.sh", "pool": "liken-1", "device": %q}
	    ],
	    "config": [%s]
	  }}}
	}`, testSinkName, testAnalogName, config)
}

// hooksIn returns the hooks of each device in the claim's CDI spec, by
// device name. It reads the file as the runtime does, without this
// operator's types.
func hooksIn(t *testing.T, dir string) map[string][]map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "audio.liken.sh-claim-1.json"))
	if err != nil {
		t.Fatalf("reading the spec: %v", err)
	}
	var spec struct {
		Devices []struct {
			Name           string
			ContainerEdits struct{ Hooks []map[string]any }
		}
	}
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatalf("parsing the spec: %v", err)
	}
	hooks := map[string][]map[string]any{}
	for _, device := range spec.Devices {
		if len(device.ContainerEdits.Hooks) > 0 {
			hooks[strings.TrimPrefix(device.Name, "claim-1-")] = device.ContainerEdits.Hooks
		}
	}
	return hooks
}

// wantHook is the hook in the field names of the CDI specification.
func wantHook() []map[string]any {
	return []map[string]any{{
		"hookName": "createRuntime",
		"path":     hookProgramPath(),
		"args":     []any{"audio-operator", "allow-realtime"},
		"timeout":  float64(10),
	}}
}

func TestPrepareAddsTheHookToTheDevicesOfTheClass(t *testing.T) {
	allowed := `{"realtime": true}`
	cases := []struct {
		name    string
		claim   string
		devices []string
	}{
		{
			name:    "a sink",
			claim:   claimWith(testSinkName, classEntry(allowed)),
			devices: []string{testSinkName},
		},
		{
			name:    "a source",
			claim:   claimWith(testSourceName, classEntry(allowed)),
			devices: []string{testSourceName},
		},
		{name: "a class that does not allow it", claim: claimWith(testSinkName, "")},
		{
			name:    "one of two requests",
			claim:   twoOutputs(configEntry(configFromClass, `"analog"`, allowed)),
			devices: []string{testAnalogName},
		},
		{
			name:    "both requests",
			claim:   twoOutputs(configEntry(configFromClass, `"hdmi", "analog"`, allowed)),
			devices: []string{testSinkName, testAnalogName},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := specDirectory(t)
			program := install(t, pluginDirectory(t, release1))
			graph := outputGraph(map[pcmAddress]string{
				{Card: 0, PCM: 3}: "hdmi",
				{Card: 0, PCM: 0}: "analog",
			})
			maps.Copy(graph.Nodes, sourceGraph("microphone").Nodes)

			plugin := testPlugin(t, c.claim, graph)
			plugin.program = program
			if entry := prepare(t, plugin, "claim-1"); entry.Error != "" {
				t.Fatalf("preparing the claim: %s", entry.Error)
			}

			want := map[string][]map[string]any{}
			for _, device := range c.devices {
				want[device] = wantHook()
			}
			if got := hooksIn(t, dir); !reflect.DeepEqual(got, want) {
				t.Errorf("hooks = %v, want %v", got, want)
			}
		})
	}
}

// The other tests set the program on a plugin that they build
// themselves. This one builds it as the operator does.
func TestTheServedPluginHasTheProgram(t *testing.T) {
	dir := specDirectory(t)
	program := install(t, pluginDirectory(t, release1))
	client := testPlugin(t, claimWith(testSinkName, classEntry(`{"realtime": true}`)), pwGraph{}).client
	plugin := newDRAPlugin(client, testInventory(), nil, newGraphFeed(), program)
	plugin.graph = staticGraph(outputGraph(map[pcmAddress]string{{Card: 0, PCM: 3}: "hdmi"}))

	if entry := prepare(t, plugin, "claim-1"); entry.Error != "" {
		t.Fatalf("preparing the claim: %s", entry.Error)
	}

	if got := hooksIn(t, dir); len(got) != 1 {
		t.Errorf("hooks = %v, want the hook of one device", got)
	}
}

func TestPrepareRefusesAClaimThatSetsRealtime(t *testing.T) {
	dir := specDirectory(t)
	program := install(t, pluginDirectory(t, release1))
	plugin := testPlugin(t, claimWith(testSinkName, claimEntry(`{"realtime": true}`)),
		outputGraph(map[pcmAddress]string{{Card: 0, PCM: 3}: "hdmi"}))
	plugin.program = program

	entry := prepare(t, plugin, "claim-1")

	if !strings.Contains(entry.Error, "only a DeviceClass can set") {
		t.Errorf("error = %q, want it to say that only a DeviceClass can set realtime", entry.Error)
	}
	if left := specFiles(t, dir); len(left) != 0 {
		t.Errorf("a refused claim left the spec files %v, want none", left)
	}
}

// The runtime refuses a container whose hook can't run, so a pod without
// the priority is better than one that never starts.
func TestPrepareNamesNoHookWithoutAWorkingProgram(t *testing.T) {
	cases := []struct {
		name    string
		install func(t *testing.T) hookProgram
	}{
		{name: "it doesn't run", install: func(t *testing.T) hookProgram {
			return installHookProgram(t.Context(), pluginDirectory(t, damaged))
		}},
		{name: "somebody deleted it", install: func(t *testing.T) hookProgram {
			program := install(t, pluginDirectory(t, release1))
			if err := os.Remove(hookProgramPath()); err != nil {
				t.Fatal(err)
			}
			return program
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := specDirectory(t)
			plugin := testPlugin(t, claimWith(testSinkName, classEntry(`{"realtime": true}`)),
				outputGraph(map[pcmAddress]string{{Card: 0, PCM: 3}: "hdmi"}))
			plugin.program = c.install(t)

			if entry := prepare(t, plugin, "claim-1"); entry.Error != "" {
				t.Fatalf("preparing the claim: %s", entry.Error)
			}

			if got := hooksIn(t, dir); len(got) != 0 {
				t.Errorf("hooks = %v, want none", got)
			}
			if got := nodeInSpec(t, dir); got != "hdmi" {
				t.Errorf("the prepared node is %q, want hdmi", got)
			}
		})
	}
}

// writeRealtimeSpec writes the spec of a claim that was prepared with the
// hook, as an earlier operator leaves it.
func writeRealtimeSpec(t *testing.T, program hookProgram) {
	t.Helper()
	edits := endpointEdits("old-name")
	edits.Hooks = program.realtimeHooks("the test")
	if err := writeCDISpec("claim-1", []cdiDevice{{
		Name:           "claim-1-" + testSinkName,
		ContainerEdits: edits,
	}}); err != nil {
		t.Fatalf("writing the spec: %v", err)
	}
}

func TestRefreshKeepsAHookOnlyWhileItsProgramWorks(t *testing.T) {
	deleted := func(t *testing.T, program hookProgram) hookProgram {
		if err := os.Remove(hookProgramPath()); err != nil {
			t.Fatal(err)
		}
		return program
	}
	stopped := func(*testing.T, hookProgram) hookProgram { return hookProgram{} }
	works := func(_ *testing.T, program hookProgram) hookProgram { return program }
	cases := []struct {
		name    string
		graph   map[pcmAddress]string
		restart func(*testing.T, hookProgram) hookProgram
		devices []string
		node    string
	}{
		{
			name:    "the node has a new name",
			graph:   map[pcmAddress]string{{Card: 0, PCM: 3}: "new-name"},
			restart: works,
			devices: []string{testSinkName},
			node:    "new-name",
		},
		{
			name:    "the node is gone",
			restart: works,
			devices: []string{testSinkName},
			node:    "old-name",
		},
		{
			name:    "the node has a new name and the program doesn't run",
			graph:   map[pcmAddress]string{{Card: 0, PCM: 3}: "new-name"},
			restart: stopped,
			node:    "new-name",
		},
		{
			name:    "the node is the same and the program doesn't run",
			graph:   map[pcmAddress]string{{Card: 0, PCM: 3}: "old-name"},
			restart: stopped,
			node:    "old-name",
		},
		{
			name:    "the node is gone and somebody deleted the program",
			restart: deleted,
			node:    "old-name",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := specDirectory(t)
			program := install(t, pluginDirectory(t, release1))
			writeRealtimeSpec(t, program)

			refreshCDISpecs(testInventory(), outputGraph(c.graph), c.restart(t, program))

			want := map[string][]map[string]any{}
			for _, device := range c.devices {
				want[device] = wantHook()
			}
			if got := hooksIn(t, dir); !reflect.DeepEqual(got, want) {
				t.Errorf("hooks = %v, want %v", got, want)
			}
			if got := nodeInSpec(t, dir); got != c.node {
				t.Errorf("the node is %q, want %q", got, c.node)
			}
		})
	}
}

// A pass must give the refresh the operator's program, or it would take
// the hook from every claim.
func TestAPassKeepsTheHook(t *testing.T) {
	operator := testReconciler(t, &slicePublishFixture{existing: publishedSlice(testDevices(), 3)},
		staticGraph(outputGraph(nil)), "pcmC0D0p", "pcmC0D3p")
	operator.program = install(t, pluginDirectory(t, release1))
	writeRealtimeSpec(t, operator.program)

	if err := operator.reconcile(t.Context()); err != nil {
		t.Fatalf("reconciling: %v", err)
	}

	want := map[string][]map[string]any{testSinkName: wantHook()}
	if got := hooksIn(t, cdiDir); !reflect.DeepEqual(got, want) {
		t.Errorf("hooks = %v, want %v", got, want)
	}
}
