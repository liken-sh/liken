package main

// The API with the real capture server of capture/. `make test-capture`
// builds that program and runs this test. CI doesn't run it. It runs the
// two halves of each file in the tests of the two programs.

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
	"github.com/liken-sh/liken/kubernetes/podtls"
)

// captureProgram is the environment variable with the path of the built
// program.
const captureProgram = "DISPLAY_CAPTURE"

// runCaptureServer starts the program on the screen of a case. It returns
// an API that dials it for node-1, and the address of its metrics.
func runCaptureServer(t *testing.T, program string, row answerCase) (*httptest.Server, string) {
	t.Helper()
	ca := podcertificatestest.NewCA(t, podcertificates.MLDSA87)
	captures, metrics := freeAddress(t), freeAddress(t)
	command := exec.CommandContext(t.Context(), program)
	command.Env = append(os.Environ(),
		"CAPTURE_ADDR="+captures, "METRICS_ADDR="+metrics, "POD_NAMESPACE="+sidecarNamespace,
		"CAPTURE_SOCKET="+row.socket(t), "CAPTURE_FFMPEG="+row.encoder(t), "CAPTURE_CONVERSION=vaapi",
		"CAPTURE_CREDENTIALS="+ca.WriteCredentials(t, captureLeafFor(t, "node-1")),
		"CAPTURE_TRUST="+ca.WriteTrust(t))
	command.Stdout, command.Stderr = os.Stdout, os.Stderr
	if err := command.Start(); err != nil {
		t.Fatalf("starting %s: %v", program, err)
	}
	t.Cleanup(func() {
		_ = command.Process.Kill()
		_ = command.Wait()
	})
	waitForReady(t, "http://"+metrics+"/readyz")

	server := newTestAPI(t, newAnswerCluster(t), newSidecarFixture(t))
	dial := func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, captures)
	}
	server.sidecar = &sidecarClient{port: sidecarPort,
		forNode: newNodeClients(podtls.DefaultSettings(), testIdentity(t, ca), dial).forNode}
	api := httptest.NewServer(server)
	t.Cleanup(api.Close)
	return api, "http://" + metrics + "/metrics"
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
		if resp, err := http.Get(address); err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
	}
	t.Fatalf("%s didn't answer with 200 in 10 s", address)
}

func TestTheAPIAndTheCaptureServerTogether(t *testing.T) {
	program := os.Getenv(captureProgram)
	if program == "" {
		t.Skipf("%s names no program; make test-capture builds it and runs this test", captureProgram)
	}
	for name, row := range answerCases(t) {
		t.Run(name, func(t *testing.T) {
			api, metrics := runCaptureServer(t, program, row)
			if row.During != "" {
				running, err := http.NewRequest(http.MethodGet, api.URL+row.During, nil)
				if err != nil {
					t.Fatal(err)
				}
				running.Header.Set("Authorization", "Bearer a-caller-token")
				resp, err := api.Client().Do(running)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = resp.Body.Close() }()
			}

			row.compare(t, row.ask(t, api))

			resp, err := http.Get(metrics)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resp.Body.Close() }()
			scrape, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			series := captureSeries(string(scrape))
			series = without(series, `display_capture_conversion{graph="vaapi"} 1`)
			if !reflect.DeepEqual(series, row.Metrics) {
				t.Errorf("the metrics are\n%s\nwant\n%s", strings.Join(series, "\n"), strings.Join(row.Metrics, "\n"))
			}
		})
	}
}

func without(lines []string, absent string) []string {
	var kept []string
	for _, line := range lines {
		if line != absent {
			kept = append(kept, line)
		}
	}
	return kept
}
