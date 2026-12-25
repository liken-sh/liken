package main

// kubectl-liken-sqlite is the kubectl plugin of sqlite-operator. kubectl finds
// it on PATH, so "kubectl liken sqlite query progress" runs this binary with
// the arguments "query progress".

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/spf13/pflag"
	"k8s.io/cli-runtime/pkg/genericclioptions"
)

// version is the release this binary was built from. The build sets it
// with -ldflags "-X main.version=...", and any other build reports
// "dev".
var version = "dev"

const (
	usageText = `kubectl liken sqlite: read a Database, and back it up

Verbs:
  query <database> [SQL]   run one statement that reads, from the argument or from the standard input
  backup <database>        write a complete SQLite file to the standard output, or to the file of -f
  lost <database>          print the edits that were lost to an edit of another node
  completion bash          print the bash completion script

Examples:
  kubectl liken sqlite query progress -n example "SELECT * FROM plays LIMIT 10"
  kubectl liken sqlite backup progress -n example -f progress.sqlite`
	nodeUsage       = "read the copy of this node (default: the copy of any keeper that is ready)"
	outputUsage     = "output format: table, json, or for query csv"
	fileUsage       = "write the backup to this file, and replace the file when the backup is complete"
	catchUpUsage    = "first wait, for at most a minute, until the copy has the durable edits of the other nodes (default: true for backup, false for query)"
	forceUsage      = "hide the warning about a version mismatch"
	versionUsage    = "print the version"
	kubeconfigUsage = "path to the kubeconfig file"
	contextUsage    = "the kubeconfig context to use"
	namespaceUsage  = "the namespace of the Database"
)

func main() {
	// An interrupt has to remove the part of a backup that is there.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	p := plugin{stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr, connect: connect}
	if err := p.run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// plugin is the command with what a test replaces.
type plugin struct {
	stdin          io.Reader
	stdout, stderr io.Writer
	connect        func(genericclioptions.RESTClientGetter) (*cluster, error)
}

type options struct {
	Database, SQL string
	Node          string
	Output        string
	File          string
	CatchUp       bool
}

// flagsOf has the flags that belong to only some of the verbs.
var flagsOf = map[string][]string{
	"query":  {"node", "output", "catch-up"},
	"backup": {"node", "file", "catch-up"},
	"lost":   {"node", "output"},
}

func (p plugin) run(ctx context.Context, args []string) error {
	// A shell completion request can end in a partial flag or an empty
	// word, which the flag parser would reject, so it is handled before
	// parsing.
	if len(args) > 0 && args[0] == "__complete" {
		return runComplete(ctx, args[1:], p.stdout)
	}

	flags := pflag.NewFlagSet("kubectl-liken-sqlite", pflag.ContinueOnError)
	flags.SetOutput(p.stderr)
	// printHelp prints the verbs and the examples before the flags, so
	// pflag's own usage, which prints only the flags, is turned off.
	flags.Usage = func() {}
	printHelp := func() {
		fmt.Fprintln(p.stderr, usageText)
		fmt.Fprintf(p.stderr, "\nFlags:\n%s", flags.FlagUsages())
	}

	var o options
	showVersion := flags.Bool("version", false, versionUsage)
	force := flags.Bool("force", false, forceUsage)
	flags.StringVar(&o.Node, "node", "", nodeUsage)
	flags.StringVarP(&o.Output, "output", "o", "table", outputUsage)
	flags.StringVarP(&o.File, "file", "f", "", fileUsage)
	flags.BoolVar(&o.CatchUp, "catch-up", false, catchUpUsage)

	// cli-runtime turns the kube flags into a REST config. Only three of
	// them are bound, to keep the help short.
	config := genericclioptions.NewConfigFlags(true)
	flags.StringVar(config.KubeConfig, "kubeconfig", *config.KubeConfig, kubeconfigUsage)
	flags.StringVar(config.Context, "context", *config.Context, contextUsage)
	flags.StringVarP(config.Namespace, "namespace", "n", *config.Namespace, namespaceUsage)

	if err := flags.Parse(args); err != nil {
		if errors.Is(err, pflag.ErrHelp) {
			printHelp()
			return nil
		}
		return err
	}
	if *showVersion {
		fmt.Fprintln(p.stdout, version)
		return nil
	}
	positional := flags.Args()
	if len(positional) == 0 {
		printHelp()
		return nil
	}
	verb := positional[0]
	if verb == "completion" {
		return completionScript(argAt(positional, 1), p.stdout)
	}
	if !slices.Contains(completionVerbs, verb) {
		return fmt.Errorf("unknown verb %q, want %s, or completion", verb, strings.Join(completionVerbs, ", "))
	}
	for _, name := range []string{"node", "output", "file", "catch-up"} {
		if flags.Changed(name) && !slices.Contains(flagsOf[verb], name) {
			return fmt.Errorf("%s has no flag --%s", verb, name)
		}
	}
	if !flags.Changed("catch-up") {
		o.CatchUp = verb == "backup"
	}
	if err := o.positionals(verb, positional[1:]); err != nil {
		return err
	}

	c, err := p.connect(config)
	if err != nil {
		return err
	}
	c.stderr = p.stderr
	c.checkVersion(ctx, *force)
	switch verb {
	case "query":
		return runQuery(ctx, c, o, p.stdin, p.stdout)
	case "backup":
		return runBackup(ctx, c, o, p.stdout)
	default:
		return runLost(ctx, c, o, p.stdout)
	}
}

func (o *options) positionals(verb string, rest []string) error {
	o.Database, o.SQL = argAt(rest, 0), argAt(rest, 1)
	most := 1
	if verb == "query" {
		most = 2
	}
	switch {
	case o.Database == "":
		return fmt.Errorf("no Database named, as in: %s progress", verb)
	case len(rest) > most && verb == "query":
		return errors.New("the SQL has to be one argument, so put it in quotes")
	case len(rest) > most:
		return fmt.Errorf("%s takes one Database, and got %q too", verb, rest[1])
	case o.Output != "table" && o.Output != "json" && (o.Output != "csv" || verb != "query"):
		return fmt.Errorf("unknown output format %q for %s, want %s", o.Output, verb, strings.Join(formatsOf(verb), " or "))
	}
	return nil
}

func formatsOf(verb string) []string {
	if verb == "query" {
		return []string{"table", "json", "csv"}
	}
	return []string{"table", "json"}
}

func argAt(positional []string, index int) string {
	if index < len(positional) {
		return positional[index]
	}
	return ""
}
