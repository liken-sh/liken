package main

import (
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"

	"github.com/liken-sh/liken/kubernetes/podcertificates"
	"github.com/liken-sh/liken/kubernetes/podcertificates/podcertificatestest"
	"github.com/liken-sh/liken/kubernetes/podtls"
)

// Only a server with a certificate of the trusted authority gets the token.
func TestTheTokenGoesOnlyToATrustedServer(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name    string
		trusted bool
	}{{"the right authority", true}, {"another authority", false}} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				own, other := podcertificatestest.NewCA(t, podcertificates.MLDSA87), podcertificatestest.NewCA(t, podcertificates.MLDSA87)
				leaf := podcertificates.ServiceAccountLeaf("audio.liken.sh", operatorNS, "audio-api", "audio-api.liken-system.svc")
				credentials := own.WriteCredentials(t, leaf)
				directory := t.TempDir()
				authority := own
				if !c.trusted {
					authority = other
				}
				for name, text := range map[string]string{audioTokenFile: "secret\n", audioAuthorityFile: string(authority.Trust())} {
					if err := os.WriteFile(filepath.Join(directory, name), []byte(text), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				var asked []string
				server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					asked = append(asked, r.Host+r.URL.Path+" "+r.Header.Get("Authorization"))
					_, _ = io.WriteString(w, "sound")
				})}
				pipe := newPipeListener()
				listener := podtls.Listen(pipe, podtls.DefaultSettings().ServerConfig(podtls.CredentialFile(credentials), nil, 0), podtls.Observer{})
				done := make(chan struct{})
				go func() { defer close(done); _ = server.Serve(listener) }()
				defer func() {
					// Both ends of the pipe say goodbye at once, and nobody
					// reads it. TLS gives up after 5 seconds.
					wait(10 * second)
					_ = server.Close()
					<-done
				}()

				body, err := newAudioAccess(directory, pipe.dial).open(t.Context(), sourceName)
				if !c.trusted {
					if err == nil || len(asked) != 0 || !errors.As(err, new(x509.UnknownAuthorityError)) {
						t.Errorf("the error is %v and the server got %q, want no request", err, asked)
					}
					return
				}
				if err != nil {
					t.Fatalf("asking for the sound: %v", err)
				}
				got, _ := io.ReadAll(body)
				_ = body.Close()
				if want := "audio-api.liken-system.svc/v1/audio/sources/" + sourceName + "/audio.wav Bearer secret"; string(got) != "sound" || len(asked) != 1 || asked[0] != want {
					t.Errorf("the server got %q and the client %q, want %q", asked, got, want)
				}
			})
		})
	}
}
