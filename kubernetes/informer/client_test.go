package informer

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
)

func TestInClusterFailsWithoutThePodsEnvironment(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	if _, err := InCluster(); err == nil {
		t.Error("InCluster returned no error with KUBERNETES_SERVICE_HOST empty, want one")
	}
}

// droppingNetwork carries TLS connections in memory. Once it drops, nothing
// arrives in either direction and no connection ends, as when a cable is
// pulled between two switches. A connection that is dialed after it is back
// works, and the older ones stay dead.
type droppingNetwork struct {
	accepted chan net.Conn
	done     <-chan struct{}

	mu   sync.Mutex
	dead chan struct{}
	down bool
}

func (n *droppingNetwork) drop() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.down = true
	close(n.dead)
}

func (n *droppingNetwork) restore() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.down, n.dead = false, make(chan struct{})
}

func (n *droppingNetwork) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	n.mu.Lock()
	down, dead := n.down, n.dead
	n.mu.Unlock()
	if down {
		ctx, cancel := context.WithTimeout(ctx, dialTimeout)
		defer cancel()
		<-ctx.Done()
		return nil, ctx.Err()
	}
	client, server := net.Pipe()
	select {
	case n.accepted <- server:
		return &droppedConn{Conn: client, dead: dead, closed: make(chan struct{})}, nil
	case <-n.done:
		return nil, net.ErrClosed
	}
}

func (n *droppingNetwork) Accept() (net.Conn, error) {
	select {
	case conn := <-n.accepted:
		return conn, nil
	case <-n.done:
		return nil, net.ErrClosed
	}
}

func (n *droppingNetwork) Close() error   { return nil }
func (n *droppingNetwork) Addr() net.Addr { return &net.UnixAddr{Name: "pipe", Net: "pipe"} }

type droppedConn struct {
	net.Conn
	dead   <-chan struct{}
	closed chan struct{}
	once   sync.Once
}

func (c *droppedConn) isDead() bool {
	select {
	case <-c.dead:
		return true
	default:
		return false
	}
}

func (c *droppedConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if c.isDead() {
		<-c.closed
		return 0, net.ErrClosed
	}
	return n, err
}

func (c *droppedConn) Write(b []byte) (int, error) {
	if c.isDead() {
		return len(b), nil
	}
	return c.Conn.Write(b)
}

func (c *droppedConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return c.Conn.Close()
}

// overNetwork serves the collection over TLS and HTTP/2, as the API server
// does, and returns the client that ForConfig builds for it.
func overNetwork(t *testing.T, fake *watchServer) (dynamic.Interface, *droppingNetwork) {
	t.Helper()
	// The bubble's clock starts in 2000, when httptest's certificate wasn't
	// valid yet, so the client doesn't check it.
	certificate := httptest.NewUnstartedServer(nil)
	certificate.StartTLS()
	tls := certificate.TLS.Clone()
	certificate.Close()
	tls.NextProtos = []string{"h2"}
	done := make(chan struct{})
	network := &droppingNetwork{accepted: make(chan net.Conn), done: done, dead: make(chan struct{})}
	server := &http.Server{Handler: fake, TLSConfig: tls}
	go func() { _ = server.ServeTLS(network, "", "") }()
	t.Cleanup(func() {
		close(done)
		_ = server.Close()
		time.Sleep(time.Minute)
	})
	client, err := ForConfig(&rest.Config{Host: "https://api.test", Dial: network.dial, TLSClientConfig: rest.TLSClientConfig{Insecure: true}})
	if err != nil {
		t.Fatalf("building the client: %v", err)
	}
	return client, network
}

func TestADroppedConnectionIsFoundWithinSeconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, network := overNetwork(t, newWatchServer(thingsPath, [][]thing{{newThing("a", "7", 1)}}))
		c := Start(t.Context(), client, Source{Resource: thingResource}, Options{UnreadyOnWatchError: true})
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		if !c.Synced() {
			t.Fatal("Synced() = false after ten quiet minutes, want true")
		}

		// The reflector waits up to 1.6 seconds between the end of the dead
		// connection and its next request.
		found := pingAfter + pingLimit + 1600*time.Millisecond + answerTime
		network.drop()
		time.Sleep(found)
		synctest.Wait()
		if c.Synced() {
			t.Errorf("Synced() = true %s after the network dropped, want false", found)
		}
		time.Sleep(10 * time.Minute)
		network.restore()
		time.Sleep(10 * time.Second)
		synctest.Wait()
		if !c.Synced() {
			t.Error("Synced() = false 10 seconds after the network returned, want true")
		}
	})
}
