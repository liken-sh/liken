package informer

import (
	"net"
	"net/http"
	"time"

	utilnet "k8s.io/apimachinery/pkg/util/net"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
)

// A watch is quiet while nothing changes, so a connection that the network
// dropped looks like one with no news. The kernel doesn't notice for many
// minutes, because the client has nothing to send. HTTP/2 pings do: when a
// connection has been quiet for pingAfter, the client sends one, and it
// closes the connection when no answer arrives within pingLimit. client-go's
// defaults are 30 and 15 seconds. dialTimeout replaces client-go's 30 seconds,
// so that a new connection doesn't wait long for a network that has returned.
const (
	pingAfter   = 5 * time.Second
	pingLimit   = 3 * time.Second
	dialTimeout = 3 * time.Second
)

// InCluster builds the dynamic client for the watches from the pod's
// ServiceAccount, the same credentials apiclient.InCluster reads.
func InCluster() (dynamic.Interface, error) {
	return InClusterAt("")
}

// InClusterAt is InCluster with an explicit API server address, for the
// reason given at apiclient.InClusterOptions.Server. An empty server
// uses the address from the pod's environment.
func InClusterAt(server string) (dynamic.Interface, error) {
	config, err := rest.InClusterConfig()
	if err != nil {
		return nil, err
	}
	if server != "" {
		config.Host = server
	}
	return ForConfig(config)
}

// ForConfig builds a dynamic client for watches, which finds a dead
// connection within seconds. A program that has its own configuration calls
// it in place of dynamic.NewForConfig. It doesn't change config. A Transport
// or a Dial that config has stays as it is.
func ForConfig(config *rest.Config) (dynamic.Interface, error) {
	config = rest.CopyConfig(config)
	if config.Transport == nil {
		if config.Dial == nil {
			// client-go shares one transport between the clients that have the
			// same TLS options, and a Dial of its own gives this client a
			// transport of its own. Otherwise setPings could change one that
			// is already in use.
			config.Dial = (&net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}).DialContext
		}
		config.Wrap(setPings)
	}
	return dynamic.NewForConfig(config)
}

// setPings sets the times of the pings on client-go's transport. client-go
// itself reads them only from the environment, which every manifest would
// then have to set.
func setPings(client http.RoundTripper) http.RoundTripper {
	inner := client
	for {
		if transport, ok := inner.(*http.Transport); ok {
			if transport.HTTP2 == nil {
				transport.HTTP2 = &http.HTTP2Config{}
			}
			transport.HTTP2.SendPingTimeout, transport.HTTP2.PingTimeout = pingAfter, pingLimit
			return client
		}
		wrapper, ok := inner.(utilnet.RoundTripperWrapper)
		if !ok {
			return client
		}
		inner = wrapper.WrappedRoundTripper()
	}
}
