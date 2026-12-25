package peers

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
	"github.com/liken-sh/liken/sqlite-operator/watchdir"
)

func project(t testing.TB, dir string, ca *podcertificatestest.CA, node string, trust []byte) {
	check(t, os.WriteFile(filepath.Join(dir, "credentials.pem"), ca.Credentials(t, leaf(node)), 0600))
	check(t, os.WriteFile(filepath.Join(dir, "ca.pem"), trust, 0600))
}

func TestOverlappingCAs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, 2)
		a, b := w.pair()
		next := podcertificatestest.NewCA(t, podcertificates.ECDSAP384)
		roots := append(w.ca.Trust(), next.Trust()...)
		project(t, a.cfg.TLSDir, next, "n0", roots)
		project(t, b.cfg.TLSDir, w.ca, "n1", roots)
		a.files <- struct{}{}
		b.files <- struct{}{}
		synctest.Wait()
		equal(t, len(a.events)+len(b.events), 0)
		w.net.route("192.0.2.2:8443", b.listener)
		equal(t, receive(t, a.events), "n1 lost")
		equal(t, receive(t, b.events), "n0 hello n0")
		synctest.Wait()
		equal(t, a.up("n1"), true)
	})
}

func TestExpiryOffline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, 2)
		w.ca.LeafLifetime = time.Minute + 4*time.Second
		a := w.agent(0)
		w.ca.LeafLifetime = 0
		b := w.agent(1)
		a.start(t)
		b.start(t)
		receive(t, a.events)
		receive(t, b.events)
		a.api.SetDown(true)
		end := receive(t, a.expiry)
		equal(t, receive(t, a.refused), "LeafExpired")
		synctest.Wait()
		equal(t, time.Now().Equal(end), true)
		equal(t, a.up("n1"), false)
		equal(t, b.up("n0"), false)
		project(t, a.cfg.TLSDir, w.ca, "n0", w.ca.Trust())
		a.files <- struct{}{}
		equal(t, receive(t, b.events), "n0 lost")
		equal(t, receive(t, b.events), "n0 hello n0")
	})
}

// The kernel cannot wake a synctest bubble. Check the real projection
// rename separately, with a deadline in case the watch misses it.
func TestProjectionSwap(t *testing.T) {
	dir := t.TempDir()
	check(t, os.Symlink("old", filepath.Join(dir, "..data")))
	check(t, os.Symlink("new", filepath.Join(dir, "..data_tmp")))
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	changes := make(chan string, 4)
	done := make(chan error, 1)
	go func() {
		done <- watchdir.Run(ctx, dir, func() { target, _ := os.Readlink(filepath.Join(dir, "..data")); changes <- target })
	}()
	next := func() string {
		select {
		case s := <-changes:
			return s
		case <-ctx.Done():
			t.Fatal("missed the projection")
			return ""
		}
	}
	equal(t, next(), "old")
	check(t, os.Rename(filepath.Join(dir, "..data_tmp"), filepath.Join(dir, "..data")))
	equal(t, next(), "new")
	cancel()
	select {
	case err := <-done:
		check(t, err)
	case <-time.After(3 * time.Second):
		t.Fatal("watch did not stop")
	}
}

func TestNewHandshakeUsesRenewedLeaf(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, 2)
		a := w.agent(0)
		a.start(t)
		first := w.connect("one")
		next := podcertificatestest.NewCA(t, podcertificates.ECDSAP384)
		project(t, a.cfg.TLSDir, next, "n0", append(w.ca.Trust(), next.Trust()...))
		a.files <- struct{}{}
		synctest.Wait()
		check(t, writeFrame(first, data, []byte("still here")))
		equal(t, receive(t, a.events), "n1 one")
		equal(t, receive(t, a.events), "n1 still here")
		w.ca.Trusted = append(w.ca.Trusted, next.Issuing.Certificate)
		second := w.connect("two")
		check(t, second.ConnectionState().PeerCertificates[0].CheckSignatureFrom(next.Issuing.Certificate))
	})
}

func TestBrokenProjectionRefusesNewHandshakes(t *testing.T) {
	for _, test := range []struct {
		name  string
		spoil func(t *testing.T, w *world, dir string) error
	}{
		{"no CA in the file", func(_ *testing.T, _ *world, dir string) error {
			return os.WriteFile(filepath.Join(dir, "ca.pem"), nil, 0o600)
		}},
		{"no file of the CAs", func(_ *testing.T, _ *world, dir string) error { return os.Remove(filepath.Join(dir, "ca.pem")) }},
		{"no certificate", func(_ *testing.T, _ *world, dir string) error {
			return os.Remove(filepath.Join(dir, "credentials.pem"))
		}},
		{"half a certificate", func(_ *testing.T, _ *world, dir string) error {
			return os.Truncate(filepath.Join(dir, "credentials.pem"), 100)
		}},
		{"the certificate of another node", func(t *testing.T, w *world, dir string) error {
			project(t, dir, w.ca, "n1", w.ca.Trust())
			return nil
		}},
		{"no certificate of an agent", func(t *testing.T, w *world, dir string) error {
			id := leaf("n0")
			id.URI += "x"
			return os.WriteFile(filepath.Join(dir, "credentials.pem"), w.ca.Credentials(t, id), 0o600)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, 2)
				a := w.agent(0)
				a.start(t)
				check(t, test.spoil(t, w, a.cfg.TLSDir))
				a.files <- struct{}{}
				equal(t, receive(t, a.refused), "ProjectionFailed")
				c := w.caller(w.ca, leaf("n1"))
				equal(t, c.Handshake() != nil, true)
			})
		})
	}
}

func TestRenewalWakesOfflineSender(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, 2)
		w.ca.LeafLifetime = time.Minute + 3*time.Second
		a := w.agent(0)
		w.ca.LeafLifetime = 0
		b := w.agent(1)
		a.start(t)
		b.start(t)
		receive(t, a.events)
		receive(t, b.events)
		equal(t, receive(t, a.refused), "LeafExpired")
		synctest.Wait()
		equal(t, receive(t, b.events), "n0 lost")
		project(t, a.cfg.TLSDir, w.ca, "n0", w.ca.Trust())
		a.files <- struct{}{}
		synctest.Wait()
		equal(t, len(b.events), 1)
		equal(t, receive(t, b.events), "n0 hello n0")
	})
}

func TestExpiredFilesAtOfflineStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, 2)
		// The signer dates the leaf one minute back for clock skew.
		w.ca.LeafLifetime = 59 * time.Second
		a := w.agent(0)
		a.api.SetDown(true)
		a.start(t)
		equal(t, receive(t, a.refused), "LeafExpired")
		equal(t, receive(t, a.expiry).Before(time.Now()), true)
		c := w.caller(w.ca, leaf("n1"))
		equal(t, c.Handshake() != nil, true)
	})
}
