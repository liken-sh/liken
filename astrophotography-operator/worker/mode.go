package worker

import (
	"flag"
	"fmt"
	"io"

	"github.com/liken-sh/liken/astrophotography-operator/outbox"
	platesolver "github.com/liken-sh/liken/celestial/plate-solver/client"
)

// ParseOptions parses the worker mode's flags into an Extractor.
func ParseOptions(args []string, output io.Writer) (Extractor, error) {
	flags := flag.NewFlagSet("worker", flag.ContinueOnError)
	flags.SetOutput(output)
	directory := flags.String("outbox", outbox.Root, "the directory where the outbox claim is mounted")
	socket := flags.String("plate-solver", "", "the path of plate-solver's socket")
	if err := flags.Parse(args); err != nil {
		return Extractor{}, err
	}
	if flags.NArg() > 0 {
		return Extractor{}, fmt.Errorf("the worker mode takes no arguments, and was given %q", flags.Args())
	}
	return Extractor{Outbox: *directory, PlateSolver: platesolver.New(platesolver.Socket(*socket))}, nil
}
