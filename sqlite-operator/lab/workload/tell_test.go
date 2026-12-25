package main

import (
	"fmt"
	"net"
	"slices"
	"testing"
)

func TestToldTakesEachNameOnceWhenConnectionsBreak(t *testing.T) {
	socket := fmt.Sprintf("@tell-%x", makeID()) // The path of a file can be too long.
	l, err := net.Listen("unix", socket)
	must(t, err)
	defer l.Close()
	names := told(l)
	broken := func(text string) {
		c, err := net.Dial("unix", socket)
		must(t, err)
		fmt.Fprint(c, text)
		c.Close()
	}
	done := make(chan []string)
	go func() {
		var got []string
		for name := range names {
			got = append(got, name)
		}
		done <- got
	}()
	broken("bef")
	broken("before\n") // It arrives, and the answer is lost.
	for _, name := range []string{"before", "import", "import", "after", ""} {
		must(t, tell("unix", socket, name))
	}
	if got := <-done; !slices.Equal(got, []string{"before", "import", "after"}) {
		t.Fatal(got)
	}
}
