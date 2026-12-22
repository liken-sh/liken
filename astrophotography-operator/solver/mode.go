package solver

import (
	"flag"
	"fmt"
	"io"

	platesolver "github.com/liken-sh/liken/celestial/plate-solver/client"
)

// ParseOptions reads the flags of the solver mode and returns its server.
func ParseOptions(args []string, logs io.Writer) (*Server, error) {
	flags := flag.NewFlagSet("solver", flag.ContinueOnError)
	flags.SetOutput(logs)
	socket := flags.String("plate-solver", "", "the path of plate-solver's socket")
	if err := flags.Parse(args); err != nil {
		return nil, err
	}
	if flags.NArg() > 0 {
		return nil, fmt.Errorf("the solver mode takes flags only, and was given the arguments %q", flags.Args())
	}
	return NewServer(platesolver.New(platesolver.Socket(*socket)), logs), nil
}
