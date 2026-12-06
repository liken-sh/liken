package podtls

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"time"
)

// CredentialFile reads the credential bundle that the kubelet writes for
// a podCertificate projection: the private key, then the certificate
// chain, in one PEM file. Each call reads the file again.
func CredentialFile(path string) func() (*tls.Certificate, error) {
	return func() (*tls.Certificate, error) {
		bundle, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		// X509KeyPair takes the CERTIFICATE blocks from its first argument
		// and the key block from its second, and skips every other block,
		// so the one file serves as both.
		certificate, err := tls.X509KeyPair(bundle, bundle)
		if err != nil {
			return nil, fmt.Errorf("reading the credential bundle %s: %w", path, err)
		}
		return &certificate, nil
	}
}

// TrustFiles reads the CA certificates of each file into one pool. A
// file that does not exist adds no CA, because the kubelet writes no
// file for an optional clusterTrustBundle projection whose signer has no
// bundle. The pool must have at least one CA, so a program with no trust
// refuses every peer with a message that names the files.
func TrustFiles(paths ...string) func() (*x509.CertPool, error) {
	return func() (*x509.CertPool, error) {
		pool := x509.NewCertPool()
		added := false
		for _, path := range paths {
			bundle, err := os.ReadFile(path)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, err
			}
			added = pool.AppendCertsFromPEM(bundle) || added
		}
		if !added {
			return nil, fmt.Errorf("the trust files %q contain no CA certificate", paths)
		}
		return pool, nil
	}
}

// ServerConfig is the configuration of a server that presents the
// certificate that certificate reads, and checks a client's certificate
// against the CAs that clientCAs reads, as clientAuth says. Both are
// read at each handshake. A nil clientCAs asks no client for a
// certificate.
func (s Settings) ServerConfig(certificate func() (*tls.Certificate, error), clientCAs func() (*x509.CertPool, error),
	clientAuth tls.ClientAuthType) *tls.Config {
	base := s.base()
	base.GetConfigForClient = func(*tls.ClientHelloInfo) (*tls.Config, error) {
		config := s.base()
		served, err := certificate()
		if err != nil {
			return nil, err
		}
		config.Certificates = []tls.Certificate{*served}
		if clientCAs != nil {
			if config.ClientCAs, err = clientCAs(); err != nil {
				return nil, err
			}
			config.ClientAuth = clientAuth
		}
		return config, nil
	}
	return base
}

// ClientConfig is the configuration of a client that checks the
// server's certificate against the CAs that roots reads, for the name
// that the handshake sends: serverName, or the host that net/http sets
// on a clone of a configuration with no serverName. A handshake with no
// name fails, because a leaf of any server of the CA would pass. The
// client presents the certificate that certificate reads when the
// server asks for one, and a nil certificate presents none. The client
// reads the CAs and its certificate again at each handshake.
func (s Settings) ClientConfig(certificate func() (*tls.Certificate, error), roots func() (*x509.CertPool, error),
	serverName string) *tls.Config {
	config := s.base()
	config.ServerName = serverName
	// crypto/tls checks the chain against RootCAs, a pool that it reads
	// once, when the configuration is built. The kubelet replaces the CA
	// files when the trust bundle changes, and a client with a fixed pool
	// then refuses a server whose leaf a new CA signed. So
	// InsecureSkipVerify turns off
	// the check against RootCAs, and VerifyConnection makes the same
	// check with the CAs that roots reads for this handshake: the chain,
	// the server's name, and the ServerAuth key usage. crypto/tls calls VerifyConnection on every handshake,
	// resumed ones too, and stops the handshake when it returns an error.
	// InsecureSkipVerify also leaves on the check of the server's
	// signature over the handshake, which proves that the server has the
	// private key of the leaf. The example of Config.VerifyConnection in
	// the crypto/tls documentation shows the same pattern.
	config.InsecureSkipVerify = true
	config.VerifyConnection = func(state tls.ConnectionState) error {
		pool, err := roots()
		if err != nil {
			return err
		}
		return verifyServer(state, pool)
	}
	if certificate != nil {
		config.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			return certificate()
		}
	}
	return config
}

// verifyServer checks the server's chain. crypto/tls refuses a server
// that sends no certificate before VerifyConnection runs, so the chain
// has a leaf.
func verifyServer(state tls.ConnectionState, roots *x509.CertPool) error {
	if state.ServerName == "" {
		return errors.New("the client has no server name to check the server's leaf against; set the configuration's ServerName")
	}
	intermediates := x509.NewCertPool()
	for _, cert := range state.PeerCertificates[1:] {
		intermediates.AddCert(cert)
	}
	_, err := state.PeerCertificates[0].Verify(x509.VerifyOptions{
		DNSName:       state.ServerName,
		Roots:         roots,
		Intermediates: intermediates,
		CurrentTime:   time.Now(),
		KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	})
	return err
}

func (s Settings) base() *tls.Config {
	return &tls.Config{MinVersion: s.MinVersion, CurvePreferences: s.Groups}
}
