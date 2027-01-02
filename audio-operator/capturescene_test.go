package main

// A PipeWire daemon with a session manager and without a sound card, for
// the tests that hear real sound. testdata/capture/nodes.json has its
// nodes: each sink is a null sink, and each source reads raw samples from
// a pipe in the directory of the scene.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// sceneNode is one entry of testdata/capture/nodes.json.
type sceneNode struct {
	Name      string      `json:"name"`
	Direction pwDirection `json:"direction"`
	Rate      int         `json:"rate"`
	Channels  int         `json:"channels"`
	Positions []string    `json:"positions"`
}

// sceneConfig is the part of pipewire.conf that doesn't depend on the
// nodes.
const sceneConfig = `
context.properties = { core.daemon = true core.name = pipewire-0 support.dbus = false default.clock.rate = 48000 }
context.spa-libs = {
  audio.convert.* = audioconvert/libspa-audioconvert
  support.* = support/libspa-support
}
context.modules = [
  { name = libpipewire-module-protocol-native }
  { name = libpipewire-module-metadata }
  { name = libpipewire-module-spa-node-factory }
  { name = libpipewire-module-client-node }
  { name = libpipewire-module-client-device }
  { name = libpipewire-module-access }
  { name = libpipewire-module-adapter }
  { name = libpipewire-module-link-factory }
  { name = libpipewire-module-session-manager }
%s]
context.objects = [
  { factory = spa-node-factory args = { factory.name = support.node.driver node.name = clock node.group = pipewire.dummy priority.driver = 1 } }
%s]
`

func sceneNodes(t *testing.T) []sceneNode {
	t.Helper()
	data, err := os.ReadFile("testdata/capture/nodes.json")
	if err != nil {
		t.Fatal(err)
	}
	var nodes []sceneNode
	if err := json.Unmarshal(data, &nodes); err != nil {
		t.Fatal(err)
	}
	return nodes
}

// writeSceneConfig writes the configuration of the daemon and returns its
// path.
func writeSceneConfig(t *testing.T, directory string) string {
	t.Helper()
	var modules, objects strings.Builder
	for _, node := range sceneNodes(t) {
		positions := strings.Join(node.Positions, " ")
		if node.Direction == directionSink {
			fmt.Fprintf(&objects, "  { factory = adapter args = { factory.name = support.null-audio-sink "+
				"node.name = %s media.class = Audio/Sink audio.rate = %d audio.position = [ %s ] } }\n",
				node.Name, node.Rate, positions)
			continue
		}
		fmt.Fprintf(&modules, "  { name = libpipewire-module-pipe-tunnel args = { tunnel.mode = source "+
			"pipe.filename = \"%s\" audio.format = S16LE audio.rate = %d audio.channels = %d "+
			"audio.position = [ %s ] stream.props = { node.name = %s media.class = Audio/Source } } }\n",
			filepath.Join(directory, node.Name), node.Rate, node.Channels, positions, node.Name)
	}
	path := filepath.Join(directory, "scene.conf")
	config := fmt.Sprintf(sceneConfig, modules.String(), objects.String())
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// startScene runs PipeWire, and WirePlumber unless links is false. It
// returns the directory with the socket of PipeWire. WirePlumber links
// each stream to its target, so a stream gets no link without it.
func startScene(t *testing.T, links bool) string {
	t.Helper()
	directory := t.TempDir()
	runUntilTheEnd(t, directory, "pipewire", "-c", writeSceneConfig(t, directory))
	waitForGraph(t, directory, "stage-box")
	if links {
		runUntilTheEnd(t, directory, "wireplumber", "--profile=main-embedded")
		waitForGraph(t, directory, "WirePlumber")
		// WirePlumber links nothing before it has read the nodes.
		waitForGraph(t, directory, "default.audio.sink")
	}
	return directory
}

// plays writes raw samples into the pipe of a source until the test ends,
// a hundredth of a second at a time. The source reads nothing while it is
// idle, and throws away what the pipe has when it starts. A full pipe ends
// in the middle of a frame, and each later sample would be in the wrong
// channel, so a block waits until the pipe is almost empty.
func plays(t *testing.T, directory, source string, samples io.Reader) {
	t.Helper()
	pipe, err := os.OpenFile(filepath.Join(directory, source), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pipe.Close() })
	block := make([]byte, blockOf(t, source))
	go func() {
		for next := time.Now(); ; next = next.Add(10 * time.Millisecond) {
			time.Sleep(time.Until(next))
			unread, err := unix.IoctlGetInt(int(pipe.Fd()), unix.TIOCINQ)
			if err != nil {
				return
			}
			if unread > 2*len(block) {
				continue
			}
			if _, err := io.ReadFull(samples, block); err != nil {
				return
			}
			if _, err := pipe.Write(block); err != nil {
				return
			}
		}
	}()
}

// blockOf returns the size of a hundredth of a second of a node's sound.
func blockOf(t *testing.T, name string) int {
	t.Helper()
	for _, node := range sceneNodes(t) {
		if node.Name == name {
			return node.Rate / 100 * node.Channels * 2
		}
	}
	t.Fatalf("testdata/capture/nodes.json has no node %s", name)
	return 0
}

// zeros is a microphone that hears nothing.
type zeros struct{}

func (zeros) Read(into []byte) (int, error) {
	clear(into)
	return len(into), nil
}

func sceneEnvironment(directory string) []string {
	return append(os.Environ(), "PIPEWIRE_RUNTIME_DIR="+directory, "XDG_RUNTIME_DIR="+directory,
		"XDG_STATE_HOME="+directory, "HOME="+directory)
}

func runUntilTheEnd(t *testing.T, directory, program string, arguments ...string) {
	t.Helper()
	command := exec.Command(program, arguments...)
	command.Env = sceneEnvironment(directory)
	command.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	log := &bytes.Buffer{}
	command.Stderr = log
	if err := command.Start(); err != nil {
		t.Fatalf("starting %s: %v", program, err)
	}
	t.Cleanup(func() {
		_ = command.Process.Kill()
		_ = command.Wait()
		if t.Failed() {
			t.Logf("%s said:\n%s", program, log)
		}
	})
}

// waitForGraph waits until pw-dump prints the text.
func waitForGraph(t *testing.T, directory, text string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		command := exec.Command("pw-dump")
		command.Env = sceneEnvironment(directory)
		if graph, err := command.Output(); err == nil && strings.Contains(string(graph), text) {
			return
		}
	}
	t.Fatalf("the graph has no %s after 10 s", text)
}
