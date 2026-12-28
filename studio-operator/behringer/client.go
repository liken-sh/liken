package behringer

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/liken-sh/liken/kubernetes/conditions"
	"github.com/liken-sh/liken/studio-operator/mixer"
)

// A mixer that is off stays off for hours, and nothing announces that it
// came back: UDP has no connection to refuse or accept, and the mixer
// sends nothing until a client asks. So the client has to ask on a
// timer. The wait between attempts doubles up to maxBackoff, because an
// attempt resolves the mixer's name and sends queries to a network where
// nobody listens. maxBackoff is also about how long a person waits after
// they turn the mixer on.
const (
	minBackoff  = 5 * time.Second
	maxBackoff  = time.Minute
	dialTimeout = 5 * time.Second
)

// Client is the connection to one mixer. It implements mixer.Driver.
type Client struct {
	address  string
	listener func()

	// Dial opens the connection. When nil, the client uses the
	// network's UDP.
	Dial func(ctx context.Context, network, address string) (net.Conn, error)

	// muting takes each mute to the session. Nobody receives from it while
	// there is no session.
	muting chan *muteRequest

	mutex sync.Mutex
	state mixer.State
}

var _ mixer.Driver = (*Client)(nil)

// NewClient returns a client for the mixer at address, a host name or an
// IP address with an optional port. The client calls listener each time
// its state changes, from the goroutine of Run, so listener must not
// block.
func NewClient(address string, listener func()) *Client {
	return &Client{
		address:  Endpoint(address),
		listener: listener,
		Dial:     (&net.Dialer{}).DialContext,
		muting:   make(chan *muteRequest),
		state:    mixer.State{Reachable: conditions.Unknown},
	}
}

// State returns the last state that the client published.
func (c *Client) State() mixer.State {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return c.state
}

// Run holds one session after another until ctx ends. A session ends
// when the mixer stops answering.
func (c *Client) Run(ctx context.Context) {
	wait := minBackoff
	for {
		answered, err := c.connect(ctx)
		if ctx.Err() != nil {
			return
		}
		c.lose(err)
		if answered {
			wait = minBackoff
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(wait*2, maxBackoff)
	}
}

// connect opens a connection and runs a session on it. The session's
// error says why it ended, and answered is true when the mixer answered
// at least once.
func (c *Client) connect(ctx context.Context) (answered bool, err error) {
	conn, err := open(ctx, c.Dial, c.address)
	if err != nil {
		return false, err
	}
	s := &session{client: c, conn: conn}
	err = s.run(ctx)
	return s.identity != nil, err
}

// cause returns the reason inside a network error. The text of a
// *net.OpError has the local port, which is different for each attempt,
// so a message with it would change the status each time.
func cause(err error) error {
	var lookup *net.DNSError
	var operation *net.OpError
	switch {
	case errors.As(err, &lookup) && lookup.IsNotFound:
		return fmt.Errorf("no address found for the host %q", lookup.Name)
	case errors.As(err, &lookup):
		return fmt.Errorf("the lookup of the host %q failed", lookup.Name)
	case errors.As(err, &operation):
		return operation.Err
	}
	return err
}

// lose publishes that the mixer is unreachable and keeps the last
// reading.
func (c *Client) lose(err error) {
	c.publish(mixer.State{Reachable: conditions.False, Failure: err.Error(), Reading: c.State().Reading})
}

func (c *Client) publish(next mixer.State) {
	c.mutex.Lock()
	changed := !next.Equal(c.state)
	c.state = next
	c.mutex.Unlock()
	if changed {
		c.listener()
	}
}
