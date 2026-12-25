package main

// This file runs the subcommand "read" of the operator's binary in a pod, and
// gives its answer to a function while it arrives.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"
	"k8s.io/streaming/pkg/httpstream"

	"github.com/liken-sh/liken/sqlite-operator/reads"
)

// execer runs reads.Command at a place.
type execer func(ctx context.Context, at place, stdin io.Reader, stdout, stderr io.Writer) error

// execThrough uses the WebSocket protocol, which every API server that can run
// the operator has.
func execThrough(config *rest.Config, clientset kubernetes.Interface) execer {
	return func(ctx context.Context, at place, stdin io.Reader, stdout, stderr io.Writer) error {
		target := clientset.CoreV1().RESTClient().Get().Namespace(at.Namespace).Resource("pods").Name(at.Pod).SubResource("exec").
			VersionedParams(&corev1.PodExecOptions{Container: at.Container, Command: reads.Command, Stdin: true, Stdout: true, Stderr: true}, scheme.ParameterCodec).URL()
		e, err := remotecommand.NewWebSocketExecutor(config, http.MethodGet, target.String())
		if err != nil {
			return err
		}
		return e.StreamWithContext(ctx, remotecommand.StreamOptions{Stdin: stdin, Stdout: stdout, Stderr: stderr})
	}
}

// errEarly is the error of an answer without an end.
var errEarly = errors.New("the answer of the pod ended before it was complete")

// read sends the request and gives the answer to take. Only take can say that
// an answer is complete, because an exec whose connection breaks can end
// without an error.
func (c *cluster) read(ctx context.Context, at place, r reads.Request, take func(*bufio.Reader) error) error {
	r.UID = at.UID
	request, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if len(request) >= reads.MaxRequest {
		return fmt.Errorf("the SQL is too long: the request has %d bytes, and the most is %d", len(request), reads.MaxRequest)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	out, in := io.Pipe()
	taken := make(chan error, 1)
	go func() {
		err := take(bufio.NewReaderSize(out, 64<<10))
		if err != nil && !errors.Is(err, errEarly) {
			cancel() // Nobody needs the rest.
		}
		io.Copy(io.Discard, out)
		taken <- err
	}()
	// The end of the input would tell the pod that nobody waits any more.
	stdin := io.MultiReader(bytes.NewReader(append(request, '\n')), untilDone{ctx})
	said := &saying{}
	ended := c.exec(ctx, at, stdin, in, said)
	in.Close()
	err = <-taken
	switch {
	case err == nil:
		return nil
	case !errors.Is(err, errEarly):
		return err
	}
	return fmt.Errorf("reading the copy of the node %s in the pod %s of the namespace %s: %w", at.Node, at.Pod, at.Namespace, why(at, ended, string(said.kept)))
}

// why explains an answer that is not complete.
func why(at place, ended error, said string) error {
	var upgrade *httpstream.UpgradeFailureError
	if errors.As(ended, &upgrade) {
		ended = upgrade.Cause
	}
	said = strings.TrimPrefix(strings.TrimSpace(said), "sqlite-operator: ")
	switch {
	case apierrors.IsForbidden(ended):
		return fmt.Errorf("this needs the permission to create pods/exec in the namespace %s: %w", at.Namespace, ended)
	case said != "":
		return errors.New(said)
	case ended != nil:
		return ended
	}
	return errEarly
}

// untilDone is an input that has nothing and ends with the context.
type untilDone struct{ ctx context.Context }

func (u untilDone) Read([]byte) (int, error) {
	<-u.ctx.Done()
	return 0, io.EOF
}

// saying keeps the start of what the pod says on its standard error.
// It has no other method of a buffer, because io.Copy would use ReadFrom and
// keep everything.
type saying struct{ kept []byte }

const mostSaid = 16 << 10

func (s *saying) Write(b []byte) (int, error) {
	s.kept = append(s.kept, b[:min(len(b), mostSaid-len(s.kept))]...)
	return len(b), nil
}

// nextLine reads one line of an answer.
func nextLine(in *bufio.Reader) (line reads.Line, err error) {
	raw, err := in.ReadBytes('\n')
	if err != nil {
		return line, errEarly
	}
	if err := json.Unmarshal(raw, &line); err != nil {
		return line, fmt.Errorf("reading the answer of the pod, which can be from another release than this plugin: %w", err)
	}
	return line, nil
}
