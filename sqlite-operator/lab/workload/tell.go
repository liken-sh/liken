package main

import (
	"bufio"
	"fmt"
	"net"
	"strings"
	"time"
)

// Only the programs of the same pod can reach an abstract socket.
const tellSocket = "@lab-tell"

// told gives each name that another program of the pod tells this one. An empty
// name ends it. A drill does not hold one connection open for the whole
// measurement, because the connection to a pod can break. When the drill gets
// no answer it says the same name again, so a name that repeats is taken once.
func told(l net.Listener) <-chan string {
	names := make(chan string)
	go func() {
		defer close(names)
		last := ""
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_ = c.SetDeadline(time.Now().Add(10 * time.Second))
			name, err := bufio.NewReader(c).ReadString('\n')
			name = strings.TrimSuffix(name, "\n")
			// A connection that broke gives a part of a name.
			whole := err == nil
			if whole && name != "" && name != last {
				names <- name
				last = name
			}
			if whole {
				fmt.Fprintln(c, "ok")
			}
			c.Close()
			if whole && name == "" {
				return
			}
		}
	}()
	return names
}

func tell(network, address, name string) error {
	c, err := net.DialTimeout(network, address, 5*time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(20 * time.Second))
	if _, err = fmt.Fprintln(c, name); err != nil {
		return err
	}
	answer, err := bufio.NewReader(c).ReadString('\n')
	if err == nil && answer != "ok\n" {
		err = fmt.Errorf("the answer is %q", answer)
	}
	return err
}
