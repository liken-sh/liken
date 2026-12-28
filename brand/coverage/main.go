// coverage turns the coverage data from a repository's tests into one
// self-contained HTML report.
//
// Each component's Makefile runs it from the component's docs module,
// which declares it as a tool:
//
//	go tool coverage -title <name> -out coverage.html [-root <dir>] [-label <name>] <input>...
//
// An input is a Go coverage profile (go test -coverprofile) or a
// Cobertura report (cargo llvm-cov --cobertura), so a component with Go
// and Rust code gets one page for both. The program reads the format
// from the content of each file, so the files can have any name. For a
// Go profile the page counts statements, the unit that go-test-coverage
// counts, so the page and the coverage gate show the same total. For a
// Cobertura report it counts lines. The page states the unit of every
// number.
//
// The manual's site and the release channel publish the page, so it is
// one file: it inlines the shared stylesheet and runs no JavaScript. The
// one thing that it loads is the web fonts, which both sites serve at
// /brand/fonts/. A page that you open from a file has no such path, and
// draws its text in the system's font. The page starts with a summary of
// each input, then a table of every file, then each source file with
// numbered lines, colored to show which lines the tests ran. A site
// that serves the page at /coverage.html sets the theme's coverage
// parameter, and every page's footer then links to it.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
)

// usage is the -h help text and the error for a wrong command line.
const usage = "usage: coverage [-title <name>] [-label <name>] [-root <dir>] " +
	"-out <file> <input> [<input>...]"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "coverage: %v\n", err)
		os.Exit(1)
	}
}

// labels collects the repeated -label flag, which names the inputs on
// the page in order. A Cobertura report does not record its language,
// so without a label the page shows the input's file name.
type labels []string

func (l *labels) String() string { return strings.Join(*l, ", ") }

func (l *labels) Set(value string) error {
	*l = append(*l, value)
	return nil
}

func run(args []string) error {
	flags := flag.NewFlagSet("coverage", flag.ContinueOnError)
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), usage)
		flags.PrintDefaults()
	}
	var names labels
	flags.Var(&names, "label", "name the inputs on the page, one -label for each, in order")
	out := flags.String("out", "", "write the report to this file")
	root := flags.String("root", ".", "the source tree the inputs describe")
	title := flags.String("title", "Test coverage", "the report's heading")
	if err := flags.Parse(args); err != nil {
		// flags.Usage has printed the help text, so -h succeeds.
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	inputs := flags.Args()
	if len(inputs) == 0 || *out == "" {
		return fmt.Errorf("coverage needs -out and at least one input\n%s", usage)
	}
	if len(names) > len(inputs) {
		return fmt.Errorf("the command line has %d -label flags and %d inputs, and each -label names one input", len(names), len(inputs))
	}

	sources := make([]*Source, 0, len(inputs))
	for i, input := range inputs {
		source, err := Read(input, *root)
		if err != nil {
			return err
		}
		if i < len(names) {
			source.Label = names[i]
		}
		sources = append(sources, source)
	}

	page, err := Render(*title, sources)
	if err != nil {
		return err
	}
	return os.WriteFile(*out, page, 0o644)
}
