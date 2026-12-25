package notify

import (
	"context"
	"strconv"
)

// Follow calls changed when it connects, and after each change of the copy,
// whether a program on this node or on another one made it. It returns the
// first error of changed, or an error when ctx ends or the agent refuses the
// connection.
//
// The calls come one after the other. When the copy changes several times
// during one of them, the next one has only the latest State. After a restart
// of the agent, changed runs again, also when nothing changed.
//
// The State says that there is something to read, and the file can be ahead of
// it. So take the cursor for the next read from [ReadState], in the
// transaction that reads the rows. When its Site is another one than before,
// read everything again.
func (c *Client) Follow(ctx context.Context, changed func(State) error) error {
	ctx, cancel := context.WithCancel(ctx)
	latest := make(chan State, 1)
	ended := make(chan struct{})
	var err error
	go func() {
		defer close(ended)
		err = c.converse(ctx, "following the changes", nil, func(m message) bool {
			if m.Changed == nil {
				return false
			}
			site, wrong := strconv.ParseInt(m.Site, 10, 64)
			if wrong != nil {
				return false
			}
			// This goroutine always reads, because the buffer of the socket
			// would keep thousands of old lines for a slow program. Only it
			// fills the channel, so the channel has room after this.
			select {
			case <-latest:
			default:
			}
			latest <- State{Site: site, Seq: *m.Changed}
			return false
		})
	}()
	defer func() {
		cancel()
		<-ended
	}()
	for {
		select {
		case s := <-latest:
			if err := changed(s); err != nil {
				return err
			}
		case <-ended:
			return err
		}
	}
}
