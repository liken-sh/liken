package peers

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
	"github.com/liken-sh/liken/kubernetes/podtls"
)

func leaf(node string) podcertificates.Leaf {
	return podcertificates.ServiceAccountLeaf("sqlite.liken.sh", "test", "sqlite-operator-node", node+".sqlite-peer")
}

func (w *world) caller(ca *podcertificatestest.CA, id podcertificates.Leaf) *tls.Conn {
	t := w.t
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	c, err := w.net.dial(ctx, "tcp", "192.0.2.1:8443")
	check(t, err)
	t.Cleanup(func() { c.Close() })
	// An agent with no certificate closes the pipe at once.
	_ = c.SetDeadline(time.Now().Add(time.Minute))
	cfg := podtls.DefaultSettings().ClientConfig(nil, func() (*x509.CertPool, error) { return w.ca.Pool(), nil }, "n0.sqlite-peer")
	if ca != nil {
		cfg = podtls.DefaultSettings().ClientConfig(podtls.CredentialFile(ca.WriteCredentials(t, id)), func() (*x509.CertPool, error) { return w.ca.Pool(), nil }, "n0.sqlite-peer")
	}
	return tls.Client(c, cfg)
}

func (w *world) hostile(name string) *tls.Conn {
	t := w.t
	ca, id := w.ca, leaf("n1")
	switch name {
	case "missing":
		ca = nil
	case "wrong signer":
		ca = podcertificatestest.NewCA(t, podcertificates.ECDSAP384)
	case "client only":
		id.ExtKeyUsages = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	case "unknown":
		id = leaf("n9")
	case "wrong account":
		id.URI += "x"
	case "wrong DNS":
		id.DNSNames = []string{"n1.invalid"}
	case "two nodes":
		id.DNSNames = append(id.DNSNames, "n2.sqlite-peer")
	}
	return w.caller(ca, id)
}

func TestRefusedIdentity(t *testing.T) {
	for _, test := range []struct{ name, reason string }{
		{"missing", "HandshakeFailed"},
		{"wrong signer", "HandshakeFailed"},
		{"client only", "InvalidIdentity"},
		{"unknown", "NotMember"},
		{"wrong account", "InvalidIdentity"},
		{"wrong DNS", "InvalidIdentity"},
		{"two nodes", "InvalidIdentity"},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, 2)
				a := w.agent(0)
				a.start(t)
				c := w.hostile(test.name)
				_ = c.Handshake()
				_, _ = c.Read(make([]byte, 1))
				equal(t, receive(t, a.refused), test.reason)
				equal(t, len(a.events), 0)
			})
		})
	}
}

func (w *world) connect(hello string) *tls.Conn {
	c := w.caller(w.ca, leaf("n1"))
	check(w.t, writeFrame(c, greeting, []byte(hello)))
	kind, _, err := readFrame(c)
	check(w.t, err)
	equal(w.t, kind, pulse)
	return c
}

func TestHostileFrames(t *testing.T) {
	for _, test := range []struct {
		name   string
		raw    []byte
		reason string
	}{
		{"huge", []byte{255, 255, 255, 255, 2}, "InvalidFrame"},
		{"short", []byte{0, 0, 0, 9, 2, 4}, "ReadTimeout"},
		{"silent", nil, "ReadTimeout"},
		{"second hello", []byte{0, 0, 0, 1, 1}, "InvalidFrame"},
		{"unknown kind", []byte{0, 0, 0, 1, 9}, "InvalidFrame"},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, 2)
				a := w.agent(0)
				a.start(t)
				c := w.connect("hi")
				equal(t, receive(t, a.events), "n1 hi")
				_, _ = c.Write(test.raw)
				equal(t, receive(t, a.refused), test.reason)
				equal(t, len(a.events), 0)
			})
		})
	}
}

func TestReplacement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, 2)
		a := w.agent(0)
		a.start(t)
		old := w.connect("one")
		check(t, writeFrame(old, data, []byte("a")))
		equal(t, receive(t, a.events), "n1 one")
		equal(t, receive(t, a.events), "n1 a")
		next := w.connect("two")
		synctest.Wait()
		equal(t, writeFrame(old, data, []byte("b")) != nil, true)
		check(t, writeFrame(next, data, []byte("c")))
		equal(t, receive(t, a.events), "n1 two")
		equal(t, receive(t, a.events), "n1 c")
	})
}

func TestNewPodClosesOldLink(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, 2)
		a := w.agent(0)
		a.start(t)
		c := w.connect("hello")
		replacement := w.members[1]
		replacement.PodUID = "uid-2"
		a.changes <- sliceEvent("MODIFIED", "v4", "IPv4", "3", w.members[0], replacement)
		synctest.Wait()
		equal(t, writeFrame(c, data, nil) != nil, true)
	})
}

func TestReplacementWaitsForLastCallback(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, 2)
		a := w.agent(0)
		release := make(chan struct{})
		a.cfg.Message = func(ctx context.Context, node string, b []byte) {
			a.events <- "started"
			// A canceled owner may still be finishing a transaction.
			select {
			case <-release:
				a.events <- "finished"
			case <-time.After(time.Second):
				t.Error("callback not released")
			}
		}
		a.start(t)
		first := w.connect("old")
		equal(t, receive(t, a.events), "n1 old")
		check(t, writeFrame(first, data, nil))
		equal(t, receive(t, a.events), "started")
		w.connect("new")
		synctest.Wait()
		equal(t, len(a.events), 0)
		close(release)
		equal(t, receive(t, a.events), "finished")
		equal(t, receive(t, a.events), "n1 new")
	})
}
