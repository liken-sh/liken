package peers

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/liken-sh/liken/kubernetes/podtls"
)

const (
	suffix = ".sqlite-peer"
	// serviceAccount is the one of the node pods.
	serviceAccount = "sqlite-operator-node"
)

type identity struct {
	pair  tls.Certificate
	roots *x509.CertPool
}

// nodeOf is the only check of who a peer is. A DNS name that is not one of a
// node says nothing, so it is ignored.
func (m *Mesh) nodeOf(cert *x509.Certificate) (string, error) {
	uri := "spiffe://sqlite.liken.sh/ns/" + m.cfg.Namespace + "/sa/" + serviceAccount
	if len(cert.URIs) != 1 || cert.URIs[0].String() != uri ||
		!slices.Contains(cert.ExtKeyUsage, x509.ExtKeyUsageServerAuth) || !slices.Contains(cert.ExtKeyUsage, x509.ExtKeyUsageClientAuth) {
		return "", fmt.Errorf("peer certificate needs URI %q and both server and client usages", uri)
	}
	var nodes []string
	for _, name := range cert.DNSNames {
		if node, ok := strings.CutSuffix(name, suffix); ok && node != "" {
			nodes = append(nodes, node)
		}
	}
	if len(nodes) != 1 {
		return "", fmt.Errorf("peer certificate has the DNS names %q, want exactly one that ends in %s", cert.DNSNames, suffix)
	}
	return nodes[0], nil
}

// Keep podtls's single-file key pair format, but cap each projection
// before decoding it. Publish both files together for each handshake.
func (m *Mesh) readIdentity() (*identity, error) {
	read := func(name string) ([]byte, error) { return readLimited(filepath.Join(m.cfg.TLSDir, name), 1<<20) }
	b, err := read("credentials.pem")
	if err != nil {
		return nil, err
	}
	pair, err := tls.X509KeyPair(b, b)
	if err != nil {
		return nil, err
	}
	node, err := m.nodeOf(pair.Leaf)
	if err != nil {
		return nil, err
	}
	if node != m.cfg.Node {
		return nil, fmt.Errorf("peer certificate names node %q, expected %q", node, m.cfg.Node)
	}
	roots := x509.NewCertPool()
	trust, err := read("ca.pem")
	if err != nil {
		return nil, err
	}
	if !roots.AppendCertsFromPEM(trust) {
		return nil, errors.New("ca.pem contains no peer CA certificate")
	}
	return &identity{pair, roots}, nil
}

// certificates reads the credentials at each change of their files. They stay
// loaded after their end, and each handshake looks at the clock. A clock that
// jumped ahead can be set right again, and no file changes then.
func (m *Mesh) certificates(ctx context.Context) error {
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	return m.watchFiles(ctx, m.cfg.TLSDir, func() {
		if timer != nil {
			timer.Stop()
		}
		id, err := m.readIdentity()
		if err != nil {
			m.credentials.Store(nil)
			slog.Error("Reading projected peer certificates", "error", err)
			m.refuse("ProjectionFailed")
			return
		}
		end := id.pair.Leaf.NotAfter
		if o := m.cfg.Observer; o != nil {
			o.LeafExpires(end)
		}
		m.credentials.Store(id)
		// The end can come with no file event, when the kubelet cannot reach
		// the API server for a renewal. The timer only reports it.
		timer = time.AfterFunc(max(0, time.Until(end)), func() { m.expired(end) })
		m.renewed()
	})
}

// usable gives the credentials for a handshake now, or the reason why there are
// none.
func (m *Mesh) usable() (id *identity, reason string) {
	id = m.credentials.Load()
	if id == nil {
		return nil, "NoCredentials"
	}
	if !time.Now().Before(id.pair.Leaf.NotAfter) {
		return nil, "LeafExpired"
	}
	return id, ""
}

func (m *Mesh) expired(end time.Time) {
	err := fmt.Errorf("peer certificate expired at %s, check API server connectivity and the sqlite.liken.sh/peer signer", end.UTC().Format(time.RFC3339))
	slog.Error("Waiting for a renewed peer certificate", "error", err)
	m.refuse("LeafExpired")
}

func (m *Mesh) renewed() {
	// A renewal can end a long outage. Wake disconnected links
	// without interrupting streams authenticated by the old leaf.
	m.mu.RLock()
	for _, p := range m.links {
		p.mu.Lock()
		if !p.live {
			signal(p.changed)
		}
		p.mu.Unlock()
	}
	m.mu.RUnlock()
}

func (id *identity) client(node string) *tls.Config {
	return podtls.DefaultSettings().ClientConfig(func() (*tls.Certificate, error) { return &id.pair, nil },
		func() (*x509.CertPool, error) { return id.roots, nil }, node+suffix)
}

func (id *identity) server() *tls.Config {
	return podtls.DefaultSettings().ServerConfig(func() (*tls.Certificate, error) { return &id.pair, nil },
		func() (*x509.CertPool, error) { return id.roots, nil }, tls.RequireAndVerifyClientCert)
}

// Reloading credentials affects new handshakes only. Both ends of each
// existing link retain the earlier of the two original leaf deadlines.
func (id *identity) until(parent context.Context, peer *x509.Certificate) (context.Context, context.CancelFunc) {
	end := id.pair.Leaf.NotAfter
	if peer.NotAfter.Before(end) {
		end = peer.NotAfter
	}
	return context.WithDeadline(parent, end)
}
