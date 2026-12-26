package sequencer

import (
	"fmt"
	"strconv"
	"strings"
)

// Address names a port in the router: the number of its client, and the
// number of the port in that client. The kernel gives a number out again
// after its holder goes, so an address is good only until the next
// change.
type Address struct {
	Client uint8
	Port   uint8
}

func (a Address) String() string {
	return fmt.Sprintf("%d:%d", a.Client, a.Port)
}

// ParseAddress reads the form that String writes, such as 20:0.
func ParseAddress(text string) (Address, error) {
	client, port, _ := strings.Cut(text, ":")
	c, clientErr := strconv.ParseUint(client, 10, 8)
	p, portErr := strconv.ParseUint(port, 10, 8)
	if clientErr != nil || portErr != nil {
		return Address{}, fmt.Errorf("reading the port address %q: want CLIENT:PORT, two numbers from 0 to 255, such as 20:0", text)
	}
	return Address{Client: uint8(c), Port: uint8(p)}, nil
}
