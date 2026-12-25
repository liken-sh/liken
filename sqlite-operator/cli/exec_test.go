package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/streaming/pkg/httpstream/wsstream"

	"github.com/liken-sh/liken/sqlite-operator/reads"
	"github.com/liken-sh/liken/sqlite-operator/reads/pod"
)

// execServer is the pods/exec of an API server, with the library that the real
// one uses. The WebSocket client of client-go always dials TCP, so this is the
// one fake here on a socket.
func execServer(t *testing.T, handle http.HandlerFunc) *cluster {
	t.Helper()
	server := httptest.NewServer(handle)
	t.Cleanup(server.Close)
	config := &rest.Config{Host: server.URL}
	clientset, err := kubernetes.NewForConfig(config)
	check(t, err)
	return &cluster{exec: execThrough(config, clientset), stderr: io.Discard}
}

// streams gives stdin, stdout, stderr, and the status.
func streams(w http.ResponseWriter, r *http.Request) (*wsstream.Conn, []io.ReadWriteCloser, error) {
	conn := wsstream.NewConn(map[string]wsstream.ChannelProtocolConfig{"v5.channel.k8s.io": {Binary: true, Channels: []wsstream.ChannelType{
		wsstream.ReadChannel, wsstream.WriteChannel, wsstream.WriteChannel, wsstream.WriteChannel, wsstream.ReadChannel,
	}}})
	_, channels, err := conn.Open(w, r)
	return conn, channels, err
}

func TestExec(t *testing.T) {
	w := newWorld(t)
	dir, _ := w.copy(`INSERT INTO plays VALUES ('film-1', 7)`)
	asked := make(chan *http.Request, 1)
	c := execServer(t, func(out http.ResponseWriter, r *http.Request) {
		asked <- r
		conn, channels, err := streams(out, r)
		if err != nil {
			return
		}
		defer conn.Close()
		if err := (pod.Places{Copies: filepath.Dir(dir)}).Serve(r.Context(), channels[0], channels[1]); err != nil {
			io.WriteString(channels[2], "sqlite-operator: "+err.Error())
			json.NewEncoder(channels[3]).Encode(metav1.Status{Status: "Failure", Reason: "NonZeroExitCode", Details: &metav1.StatusDetails{
				Causes: []metav1.StatusCause{{Type: "ExitCode", Message: "1"}}}})
			return
		}
		json.NewEncoder(channels[3]).Encode(metav1.Status{Status: "Success"})
	})
	at := place{Node: "node-1", Namespace: operatorNamespace, Pod: "agent-1", Container: agentContainer, UID: uid}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	var got rows
	check(t, c.query(ctx, at, reads.Request{Query: "SELECT id, position FROM plays -- private"}, &got))
	if len(got.all) != 1 || !slices.Equal(got.all[0], []string{"film-1", "7"}) {
		t.Errorf("the rows are %v", got.all)
	}
	r := <-asked
	if want := "/api/v1/namespaces/liken-system/pods/agent-1/exec"; r.URL.Path != want {
		t.Errorf("the path is %s, want %s", r.URL.Path, want)
	}
	if q := r.URL.Query(); q.Get("container") != "agent" || !slices.Equal(q["command"], []string{"/sqlite-operator", "read"}) || strings.Contains(r.URL.String(), "private") {
		t.Errorf("the request is %s", r.URL)
	}

	err := c.query(ctx, at, reads.Request{Query: "DROP TABLE plays"}, &rows{})
	failsWith(t, err, "in the pod agent-1 of the namespace liken-system: only a statement that reads")
}

func TestExecThatIsForbidden(t *testing.T) {
	c := execServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		json.NewEncoder(w).Encode(metav1.Status{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Status"}, Status: "Failure", Reason: metav1.StatusReasonForbidden,
			Code: http.StatusForbidden, Message: `pods "agent-1" is forbidden: User "ada" cannot create resource "pods/exec"`})
	})
	err := c.query(t.Context(), place{Node: "node-1", Namespace: operatorNamespace, Pod: "agent-1"}, reads.Request{Query: "SELECT 1"}, &rows{})
	failsWith(t, err, "permission to create pods/exec in the namespace liken-system", `User "ada" cannot create resource "pods/exec"`)
}

// TestAConnectionThatBreaks has a server that closes the connection as if the
// command had ended.
func TestAConnectionThatBreaks(t *testing.T) {
	c := execServer(t, func(w http.ResponseWriter, r *http.Request) {
		conn, channels, err := streams(w, r)
		if err != nil {
			return
		}
		io.WriteString(channels[1], `{"columns":["a"]}`+"\n")
		conn.Close()
	})
	err := c.query(t.Context(), place{Node: "node-1"}, reads.Request{Query: "SELECT 1"}, &rows{})
	if err == nil {
		t.Fatal("half an answer counts as complete")
	}
}

// TestAnInterrupt ends a read whose pod says nothing.
func TestAnInterrupt(t *testing.T) {
	ctx, interrupt := context.WithCancel(t.Context())
	left := make(chan struct{})
	c := &cluster{exec: func(ctx context.Context, _ place, stdin io.Reader, _, _ io.Writer) error {
		interrupt()
		io.Copy(io.Discard, stdin) // The input ends, so that the pod notices.
		close(left)
		return ctx.Err()
	}}
	err := c.query(ctx, place{Node: "node-1"}, reads.Request{Query: "SELECT 1"}, &rows{})
	failsWith(t, err, context.Canceled.Error())
	select {
	case <-left:
	default:
		t.Error("the pod still waits")
	}
	if errors.Is(err, errEarly) {
		t.Errorf("the error is %v", err)
	}
}
