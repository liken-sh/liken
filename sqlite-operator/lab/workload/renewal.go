package main

import (
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"time"

	"github.com/liken-sh/liken/kubernetes/podtls"
)

// Authority is the key ID of the CA that signed the leaf.
type leaf struct {
	Serial, Authority string
	Expires           int64
}

var errRefused = errors.New("the server refused the certificate")

func observe(conn net.Conn, credentials, trust, name string) (leaf, error) {
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return leaf{}, err
	}
	for _, path := range []string{credentials, trust} {
		info, err := os.Stat(path)
		if err != nil {
			return leaf{}, err
		}
		if info.Size() > 1<<20 {
			return leaf{}, errors.New("projection exceeds 1 MiB")
		}
	}
	cfg := podtls.DefaultSettings().ClientConfig(podtls.CredentialFile(credentials), podtls.TrustFiles(trust), name)
	c := tls.Client(conn, cfg)
	if err := c.Handshake(); err != nil {
		return leaf{}, err
	}
	state := c.ConnectionState()
	if state.Version != tls.VersionTLS13 {
		return leaf{}, errors.New("peer did not use TLS 1.3")
	}
	cert := state.PeerCertificates[0]
	got := leaf{Serial: cert.SerialNumber.Text(16), Authority: hex.EncodeToString(cert.AuthorityKeyId), Expires: cert.NotAfter.Unix()}
	// In TLS 1.3 the client's side ends before the server has looked at the
	// client's certificate. The server then sends an alert, or it waits for
	// a message of the protocol.
	if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		return leaf{}, err
	}
	_, err := c.Read(make([]byte, 1))
	var alert *net.OpError
	switch {
	case errors.As(err, &alert) && alert.Op == "remote error":
		return got, fmt.Errorf("%w: %w", errRefused, err)
	case errors.Is(err, io.EOF):
		// The agent has one link from each node. So this probe ends the link of
		// the real agent on its node, which connects again and ends the probe.
		return got, nil
	case err != nil && !errors.Is(err, os.ErrDeadlineExceeded):
		return got, err
	}
	return got, nil
}

// probe prints the leaf of a server. With refused, it succeeds only when the
// server refuses the credentials. Credentials of - come from the standard
// input, so that a leaf of an earlier pod needs no file in this one.
func probe(address, credentials, trust, name string, refused bool) error {
	if credentials == "-" {
		f, err := os.CreateTemp("/dev/shm", "credentials")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		_, err = io.Copy(f, io.LimitReader(os.Stdin, 1<<20))
		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
		credentials = f.Name()
	}
	c, err := net.DialTimeout("tcp", address, 5*time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	v, err := observe(c, credentials, trust, name)
	if refused && err == nil {
		return errors.New("the server accepted the certificate")
	}
	if err != nil && !(refused && errors.Is(err, errRefused)) {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(v)
}
