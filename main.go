// Norm checks the model of a project (norm.yaml) and gives an agent the part it needs.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const usage = `usage:
  norm check       [-root DIR] [-norm FILE] [-since REV]
  norm context     [-root DIR] [-norm FILE] [TOPIC|TERM|RULE|PATH]
  norm transitions [-root DIR] [-norm FILE] TERM

-root is the project directory (default "."), -norm its model (default ROOT/norm.yaml).
context without a name prints the map: the topics and their terms. For a file or a folder, a path
from the project directory, it prints the terms of its code and the rules of its tests.
With -since, banned words in documents and code count only on the lines changed since the
branch left the Git revision REV.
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
	since := flags.String("since", "", "")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if *path == "" {
		*path = filepath.Join(*root, "norm.yaml")
	}

	switch {
	case args[0] == "check" && flags.NArg() == 0:
		return check(*root, *path, *since, out)
	case *since != "":
		return errors.New(usage)
	case args[0] == "context" && flags.NArg() <= 1:
		return printContext(*root, *path, flags.Arg(0), out)
	case args[0] == "transitions" && flags.NArg() == 1:
		return printTransitions(*path, flags.Arg(0), out)
	}

	return errors.New(usage)
}

func check(root, path, since string, out io.Writer) error {
	norm, err := Load(path)
	if err != nil {
		return err
	}

	var changed changedLines
	if since != "" {
		if changed, err = linesChangedSince(root, since); err != nil {
			return err
		}
	}
	projectProblems, err := CheckProject(norm, os.DirFS(root), changed)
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
	untested := 0
	for _, rule := range norm.Rules {
		if rule.Untested != "" {
			untested++
		}
	}
	fmt.Fprintf(out, "ok: %d terms, %d rules, %d untested\n", len(norm.Terms), len(norm.Rules), untested)

	return nil
}

func printContext(root, path, name string, out io.Writer) error {
	norm, err := Load(path)
	if err != nil {
		return err
	}
	if name == "" {
		fmt.Fprint(out, Map(norm))
		return nil
	}
	project := os.DirFS(root)
	if id := strings.ToUpper(name); norm.Rules[id].Text != "" {
		named, _, _, err := readTests(norm, newRuleIDs(norm), project)
		if err != nil {
			return err
		}
		fmt.Fprint(out, RuleContext(norm, named, id))
		return nil
	}
	term, err := norm.Find(name)
	if err != nil {
		if topic, ok := norm.topic(name); ok {
			fmt.Fprint(out, TopicContext(norm, topic))
			return nil
		}
		place := filepath.ToSlash(filepath.Clean(name))
		if _, missing := fs.Stat(project, place); missing != nil {
			return err
		}
		text, err := PathContext(norm, project, place)
		fmt.Fprint(out, text)
		return err
	}
	index, err := BuildIndex(norm, project)
	if err != nil {
		return err
	}
	fmt.Fprint(out, Context(norm, index, term))

	return nil
}

func printTransitions(path, name string, out io.Writer) error {
	norm, err := Load(path)
	if err != nil {
		return err
	}
	term, err := norm.Find(name)
	if err != nil {
		return err
	}
	l := norm.Terms[term].Lifecycle
	if l == nil {
		return fmt.Errorf("term %q has no lifecycle", term)
	}
	transitions, err := l.Transitions()
	if err != nil {
		return fmt.Errorf("term %q: lifecycle: %w", term, err)
	}

	return json.NewEncoder(out).Encode(transitions)
}
