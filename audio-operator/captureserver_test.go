package main

// The API with the real capture server of capture/, and with the real
// PipeWire of capturescene_test.go. `make test-capture` builds that
// program and runs these tests. CI doesn't run them. It runs the two
// halves of each file in the tests of the two programs.

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
)

// captureProgram is the environment variable with the path of the built
// program.
const captureProgram = "AUDIO_CAPTURE"

// captureRun is the program on one PipeWire, behind an API that dials it
// for node-1.
type captureRun struct {
	api     *apiHarness
	metrics string
	process int
	scene   string
}

// runCaptureServer starts the program on the PipeWire in the directory
// scene, with the encoders that path has and with more settings.
func runCaptureServer(t *testing.T, scene, path string, settings ...string) captureRun {
	t.Helper()
	program := os.Getenv(captureProgram)
	if program == "" {
		t.Skipf("%s names no program; make test-capture builds it and runs this test", captureProgram)
	}
	ca := podcertificatestest.NewCA(t, podcertificates.MLDSA87)
	credentials := ca.WriteCredentials(t, podcertificates.ServiceAccountLeaf(signerDomain, "liken-system",
		captureServiceAccount, captureServerName("node-1")))
	captures, metrics := freeAddress(t), freeAddress(t)
	command := exec.CommandContext(t.Context(), program)
	command.Env = append(sceneEnvironment(scene), "PATH="+path,
		"CAPTURE_ADDRESS="+captures, "METRICS_ADDRESS="+metrics, "POD_NAMESPACE=liken-system",
		"CAPTURE_CREDENTIALS_FILE="+credentials, "CAPTURE_TRUST_FILE="+ca.WriteTrust(t))
	command.Env = append(command.Env, settings...)
	command.Stdout, command.Stderr = os.Stdout, os.Stderr
	if err := command.Start(); err != nil {
		t.Fatalf("starting %s: %v", program, err)
	}
	t.Cleanup(func() {
		_ = command.Process.Kill()
		_ = command.Wait()
	})
	waitForReady(t, "http://"+metrics+"/readyz")

	harness := newAPIHarness(t)
	harness.addAnswerEndpoints()
	identity := newAPIIdentity("liken-system", 168*time.Hour)
	identity.adopt(ca.Authority)
	harness.server.relay = newForwarder(identity)
	harness.server.relay.dial = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, captures)
	}
	return captureRun{api: harness, metrics: "http://" + metrics + "/metrics", process: command.Process.Pid, scene: scene}
}

func freeAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	return listener.Addr().String()
}

func waitForReady(t *testing.T, address string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if response, err := http.Get(address); err == nil {
			_ = response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return
			}
		}
	}
	t.Fatalf("%s didn't answer with 200 in 10 s", address)
}

// series reads what the program counted.
func (r captureRun) series(t *testing.T) []string {
	t.Helper()
	response, err := http.Get(r.metrics)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	scrape, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return captureSeries(string(scrape))
}

// standIns is a PATH with the script of a case as both encoders, and with
// the programs that the scripts run.
func standIns(t *testing.T, script string) string {
	t.Helper()
	directory := t.TempDir()
	for _, tool := range []string{"sh", "head", "wc", "cat"} {
		path, err := exec.LookPath(tool)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(directory, tool)); err != nil {
			t.Fatal(err)
		}
	}
	if script == "" {
		return directory
	}
	for _, encoder := range []string{"flac", "opusenc"} {
		if err := os.WriteFile(filepath.Join(directory, encoder), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return directory
}

// scene starts the PipeWire of a case, with silent sources.
func (c answerCase) scene(t *testing.T) string {
	t.Helper()
	if c.PipeWire == "down" {
		return t.TempDir()
	}
	scene := startScene(t, c.PipeWire == "running")
	plays(t, scene, "desk-mic", zeros{})
	plays(t, scene, "stage-box", zeros{})
	return scene
}

func TestTheAPIAndTheCaptureServerTogether(t *testing.T) {
	if os.Getenv(captureProgram) == "" {
		t.Skipf("%s names no program; make test-capture builds it and runs this test", captureProgram)
	}
	for name, row := range answerCases(t) {
		t.Run(name, func(t *testing.T) {
			run := runCaptureServer(t, row.scene(t), standIns(t, row.Encoder), "CAPTURE_STDBUF=/nowhere")
			for _, running := range row.During {
				response := run.api.call(t, http.MethodGet, running, nil)
				if response.StatusCode != http.StatusOK {
					t.Fatalf("the tap before the request returned %s", response.Status)
				}
				defer func() { _ = response.Body.Close() }()
			}

			row.compare(t, row.ask(t, run.api))

			if series := run.series(t); !reflect.DeepEqual(series, row.Metrics) {
				t.Errorf("the metrics are\n%s\nwant\n%s", strings.Join(series, "\n"), strings.Join(row.Metrics, "\n"))
			}
		})
	}
}

// tone is endless sound with one sample of each channel after the other.
// Each channel has a sine of its own level, in dB below full scale.
type tone struct {
	levels []float64
	at     int
	left   []byte
}

const toneRate = 48000

func (t *tone) Read(into []byte) (int, error) {
	for len(t.left) < len(into) {
		turn := math.Sin(2 * math.Pi * 1000 * float64(t.at) / toneRate)
		for _, level := range t.levels {
			sample := math.Round(turn * 32767 * math.Pow(10, -level/20))
			t.left = binary.LittleEndian.AppendUint16(t.left, uint16(int16(sample)))
		}
		t.at++
	}
	count := copy(into, t.left)
	t.left = t.left[count:]
	return count, nil
}

// levelsOf returns the level of a sine in each channel, from the last
// half second of raw samples. On a busy machine the source runs late, and
// then it plays silence for a moment. So the level is that of the upper
// quarter of the hundredths of a second, which have no such gap.
func levelsOf(t *testing.T, samples []byte, channels int) []float64 {
	t.Helper()
	const window = toneRate / 100
	frame := 2 * channels
	samples = samples[:len(samples)/frame*frame]
	if len(samples) < frame*toneRate/2 {
		t.Fatalf("there are %d bytes, want half a second", len(samples))
	}
	samples = samples[len(samples)-frame*toneRate/2:]
	levels := make([]float64, channels)
	for channel := range levels {
		var windows []float64
		for part := range slices.Chunk(samples, frame*window) {
			sum := 0.0
			for at := 2 * channel; at < len(part); at += frame {
				sample := float64(int16(binary.LittleEndian.Uint16(part[at:])))
				sum += sample * sample
			}
			windows = append(windows, math.Sqrt(2*sum/window))
		}
		slices.Sort(windows)
		levels[channel] = -20 * math.Log10(windows[len(windows)*3/4]/32767)
	}
	return levels
}

// decoders turns the body of each format into raw samples.
var decoders = map[string]string{
	"wav":  "tail -c +45",
	"flac": "flac --decode --stdout --silent --force-raw-format --endian=little --sign=signed -",
	"opus": "opusdec --quiet --rate 48000 - - 2>/dev/null",
}

// The sound arrives in its own channel at its own level, from almost full
// scale to one that a fixed limit would take for silence.
func TestTheSoundArrivesAtItsLevel(t *testing.T) {
	// Each of the 18 inputs of the interface is 3 dB below the last one.
	inputs := make([]float64, 18)
	for input := range inputs {
		inputs[input] = 3 + 3*float64(input)
	}
	cases := []struct {
		name, url string
		plays     string
		levels    []float64
		formats   []string
		within    float64
	}{
		{"18 inputs", "/v1/audio/sources/band/audio", "stage-box", inputs, []string{"wav"}, 0.3},
		{"a microphone", "/v1/audio/sources/desk/audio", "desk-mic", []float64{1}, []string{"wav", "flac", "opus"}, 0.5},
		{"a quiet microphone", "/v1/audio/sources/desk/audio", "desk-mic", []float64{50}, []string{"wav", "flac", "opus"}, 1},
		{"a Sink", "/v1/audio/sinks/kitchen/audio", "", []float64{3, 30}, []string{"wav", "flac", "opus"}, 1},
		{"a quiet Sink", "/v1/audio/sinks/kitchen/audio", "", []float64{60, 40}, []string{"wav", "flac"}, 1},
		{"a theater", "/v1/audio/sinks/theater/audio", "", []float64{3, 9, 15, 21, 27, 33}, []string{"wav", "flac"}, 0.5},
	}
	for _, row := range cases {
		for _, format := range row.formats {
			t.Run(row.name+" as "+format, func(t *testing.T) {
				if os.Getenv(captureProgram) == "" {
					t.Skipf("%s names no program", captureProgram)
				}
				scene := startScene(t, true)
				if row.plays != "" {
					plays(t, scene, row.plays, &tone{levels: row.levels})
				} else {
					playsInto(t, scene, strings.Split(row.url, "/")[4], row.levels)
				}
				run := runCaptureServer(t, scene, os.Getenv("PATH"))

				response := run.api.call(t, http.MethodGet, row.url+"."+format+"?t=,2", nil)
				body, err := io.ReadAll(response.Body)
				if err != nil || response.StatusCode != http.StatusOK {
					t.Fatalf("the tap returned %s: %v %s", response.Status, err, body)
				}

				decoder := exec.Command("sh", "-c", decoders[format])
				decoder.Stdin = bytes.NewReader(body)
				samples, err := decoder.Output()
				if err != nil {
					t.Fatalf("decoding the body: %v", err)
				}
				got := levelsOf(t, samples, len(row.levels))
				for channel, want := range row.levels {
					if math.Abs(got[channel]-want) > row.within {
						t.Errorf("channel %d is %.1f dB below full scale, want %.1f", channel, got[channel], want)
					}
				}
			})
		}
	}
}

// playsInto plays a tone into the sink of an endpoint until the test ends.
func playsInto(t *testing.T, scene, endpoint string, levels []float64) {
	t.Helper()
	sink, positions := "desk-dac", "FL,FR"
	if endpoint == "theater" {
		sink, positions = "theater", "FL,FR,FC,LFE,RL,RR"
	}
	command := exec.Command("pw-cat", "--playback", "--raw", "--format=s16", "--rate=48000", "--volume=1",
		fmt.Sprintf("--channels=%d", len(levels)), "--channel-map="+positions, "--target="+sink, "-")
	command.Env = sceneEnvironment(scene)
	command.Stdin = &tone{levels: levels}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = command.Process.Kill()
		_ = command.Wait()
	})
	waitForGraph(t, scene, "pw-cat")
}

// children returns the programs that a process started and that are still
// there.
func children(t *testing.T, process int) []string {
	t.Helper()
	files, err := filepath.Glob(fmt.Sprintf("/proc/%d/task/*/children", process))
	if err != nil || len(files) == 0 {
		t.Fatalf("finding the threads: %v, %d files", err, len(files))
	}
	var found []string
	for _, file := range files {
		// A thread can end between the two reads.
		data, _ := os.ReadFile(file)
		found = append(found, strings.Fields(string(data))...)
	}
	return found
}

// isInTheGraph returns whether PipeWire has a client or a node of the server.
func (r captureRun) isInTheGraph(t *testing.T) bool {
	t.Helper()
	command := exec.Command("pw-dump")
	command.Env = sceneEnvironment(r.scene)
	graph, err := command.Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.Contains(string(graph), "audio-capture")
}

// eventually waits until a condition is true.
func eventually(t *testing.T, what string, isTrue func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if isTrue() {
			return
		}
	}
	t.Errorf("after 5 s it is not true that %s", what)
}

// A client that leaves ends the encoder and the stream, and the server
// keeps nothing of them.
func TestAClientThatLeavesLeavesNothingBehind(t *testing.T) {
	if os.Getenv(captureProgram) == "" {
		t.Skipf("%s names no program", captureProgram)
	}
	scene := startScene(t, true)
	plays(t, scene, "desk-mic", &tone{levels: []float64{6}})
	run := runCaptureServer(t, scene, os.Getenv("PATH"))
	for _, format := range []string{"wav", "flac", "opus"} {
		response := run.api.call(t, http.MethodGet, "/v1/audio/sources/desk/audio."+format, nil)
		if _, err := io.ReadFull(response.Body, make([]byte, 40)); err != nil {
			t.Fatalf("reading the start of the %s: %v", format, err)
		}
		if !run.isInTheGraph(t) {
			t.Fatalf("PipeWire has no stream of the %s", format)
		}

		_ = response.Body.Close()

		eventually(t, format+" has no encoder", func() bool { return len(children(t, run.process)) == 0 })
		eventually(t, format+" has no stream", func() bool { return !run.isInTheGraph(t) })
	}
}

// A device that goes away in the middle of a tap breaks the body off. The
// tap doesn't go on with the sound of another room.
func TestADeviceThatGoesAwayBreaksTheBodyOff(t *testing.T) {
	if os.Getenv(captureProgram) == "" {
		t.Skipf("%s names no program", captureProgram)
	}
	scene := startScene(t, true)
	run := runCaptureServer(t, scene, os.Getenv("PATH"))
	response := run.api.call(t, http.MethodGet, "/v1/audio/sinks/theater/audio.wav", nil)
	if _, err := io.ReadFull(response.Body, make([]byte, 400)); err != nil {
		t.Fatal(err)
	}
	destroy := exec.Command("pw-cli", "destroy", "theater")
	destroy.Env = sceneEnvironment(scene)
	if said, err := destroy.CombinedOutput(); err != nil {
		t.Fatalf("destroying the node: %v: %s", err, said)
	}

	if _, err := io.Copy(io.Discard, response.Body); err == nil {
		t.Error("the body ended as if it were whole")
	}
	if series := run.series(t); !slices.Contains(series, `audio_capture_failures_total{reason="encoder"} 1`) {
		t.Errorf("the metrics are %v, want a failure", series)
	}
}

// A connection to PipeWire that breaks is a failed graph read at once, and
// not a wait for an answer that can't come. The stand-in for PipeWire
// answers with a message that the protocol doesn't allow.
func TestAConnectionThatBreaksEndsTheRequestAtOnce(t *testing.T) {
	scene := t.TempDir()
	socket, err := net.Listen("unix", filepath.Join(scene, "pipewire-0"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = socket.Close() })
	go func() {
		for {
			connection, err := socket.Accept()
			if err != nil {
				return
			}
			_, _ = connection.Write(bytes.Repeat([]byte{0xff}, 16))
			// The connection stays open, so that only the message breaks it.
			t.Cleanup(func() { _ = connection.Close() })
		}
	}()
	run := runCaptureServer(t, scene, os.Getenv("PATH"))

	response := run.api.call(t, http.MethodGet, "/v1/audio/sinks/kitchen/audio.wav?t=,1", nil)

	body, _ := io.ReadAll(response.Body)
	if response.StatusCode != http.StatusServiceUnavailable || strings.Contains(string(body), "no answer within") {
		t.Errorf("the API answered %s: %s, want a 503 for the broken connection", response.Status, body)
	}
}
