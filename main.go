// Norm checks the model of a project (norm.yaml) and gives an agent the part it needs.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const usage = `usage:
  norm check       [-root DIR] [-norm FILE]
  norm context     [-root DIR] [-norm FILE] TERM
  norm transitions [-root DIR] [-norm FILE] LIFECYCLE

-root is the project directory (default "."), -norm its model (default ROOT/norm.yaml).
`

var errProblems = errors.New("the norm has problems")

func main() {
	err := run(os.Args[1:], os.Stdout)
	switch {
	case errors.Is(err, errProblems):
		os.Exit(1)
	case err != nil:
		fmt.Fprintln(os.Stderr, "norm:", err)
		os.Exit(2)
	}
}

func run(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New(usage)
	}

	flags := flag.NewFlagSet("norm", flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprint(flags.Output(), usage) }
	root := flags.String("root", ".", "")
	path := flags.String("norm", "", "")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if *path == "" {
		*path = filepath.Join(*root, "norm.yaml")
	}

	switch {
	case args[0] == "check" && flags.NArg() == 0:
		return check(*root, *path, out)
	case args[0] == "context" && flags.NArg() == 1:
		return printContext(*root, *path, flags.Arg(0), out)
	case args[0] == "transitions" && flags.NArg() == 1:
		return printTransitions(*path, flags.Arg(0), out)
	}

	return errors.New(usage)
}

func check(root, path string, out io.Writer) error {
	norm, err := Load(path)
	if err != nil {
		return err
	}

	index, err := LoadIndex(norm, path)
	if err != nil {
		return err
	}
	if index != nil {
		if err := index.Fresh(root); err != nil {
			return err
		}
	}
	projectProblems, err := CheckProject(norm, os.DirFS(root), index)
	if err != nil {
		return err
	}

	problems := append(CheckModel(norm), projectProblems...)
	for _, p := range problems {
		fmt.Fprintln(out, p)
	}
	if len(problems) > 0 {
		fmt.Fprintf(out, "%d problems\n", len(problems))
		return errProblems
	}
	fmt.Fprintf(out, "ok: %d terms, %d lifecycles, %d invariants\n", len(norm.Terms), len(norm.Lifecycles), len(norm.Invariants))

	return nil
}

func printContext(root, path, name string, out io.Writer) error {
	norm, err := Load(path)
	if err != nil {
		return err
	}
	term, err := norm.Find(name)
	if err != nil {
		return err
	}
	docs, err := readDocs(norm, os.DirFS(root))
	if err != nil {
		return err
	}
	index, err := LoadIndex(norm, path)
	if err != nil {
		return err
	}
	fmt.Fprint(out, Context(norm, ruleTexts(docs), index, term))

	return nil
}

func printTransitions(path, name string, out io.Writer) error {
	norm, err := Load(path)
	if err != nil {
		return err
	}
	l, ok := norm.Lifecycles[name]
	if !ok {
		return fmt.Errorf("unknown lifecycle %q", name)
	}
	transitions, err := l.Transitions()
	if err != nil {
		return fmt.Errorf("lifecycle %q: %w", name, err)
	}

	return json.NewEncoder(out).Encode(transitions)
}
