// Norm checks the model of a project (norm.yaml) and gives an agent the part it needs.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
)

const usage = `norm - the terms, rules and lifecycles of a project in one file, checked against its docs, tests and code

Before a change:
  norm context                     Print the map: the topics and their terms
  norm context src/orders          What to know before you change this file or folder: its terms and rules
  norm context orders              One topic: its definitions and rules
  norm context "Order line"        One term: definition, links, lifecycle, rules, code and who uses it
  norm context ORD-1               One rule, its terms and the tests that name it
  norm context ORD-1 ORD-2 Order   Several names at once
  norm context refund              Any other word: the terms and rules that contain it

After a change:
  norm check                       Compare the norm with the documents, the tests and the code, and
                                   try every state of its lifecycles and TLA+ models
  norm check -since main           The same, but banned words count only on the lines changed since main.
                                   It also prints the rules that the tests of the changed files name

More:
  norm transitions TERM            The lifecycle of a term as JSON, for a test that replays it
  norm chart TERM                  The lifecycle of a term as a Mermaid chart of its states
  norm draft src/orders            A draft of a topic from the tests of a folder: a rule for each test,
                                   a term for each definition that a test uses. It needs no norm.yaml,
                                   and with one it prints only what the norm does not have.
                                   It ends with the functions and methods that no test calls
  norm tag ORD-1 src/a.test.ts:12  Put the ID of a rule into the name of the test on that line. Several
                                   places can follow, and the draft gives them. In a Go or Python
                                   test the ID goes into a comment after the name
  norm skill                       The guide for agents: how to use, write and start a norm
  norm skill references/norm-yaml.md
                                   All fields of norm.yaml, and what check reports
  norm version                     The version of this norm

Flags of check, context, transitions, chart, draft and tag, after the command: norm draft -root DIR src/orders
  -root DIR                        The project, default "."
  -norm FILE                       Its norm, default ROOT/norm.yaml

Exit code: 0 clean, 1 check found problems, 2 the command could not run.
No norm.yaml yet? "norm skill" has a section "Starting a norm".
`

// version is set by the build of a release. A build by "go install" takes it from the module.
var version string

var errUsage = errors.New("wrong command, run `norm` for the usage")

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
	if len(args) == 0 || slices.Contains([]string{"help", "-h", "-help", "--help"}, args[0]) {
		fmt.Fprint(out, usage)
		return nil
	}

	if args[0] == "version" || args[0] == "--version" {
		if version == "" {
			build, _ := debug.ReadBuildInfo()
			version = strings.TrimPrefix(build.Main.Version, "v")
		}
		fmt.Fprintln(out, version)
		return nil
	}

	flags := flag.NewFlagSet("norm", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // main prints the error
	root := flags.String("root", ".", "")
	path := flags.String("norm", "", "")
	since := flags.String("since", "", "")
	if err := flags.Parse(args[1:]); errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(out, usage)
		return nil
	} else if err != nil {
		return err
	}
	if *path == "" {
		*path = filepath.Join(*root, "norm.yaml")
	}

	switch {
	case args[0] == "check" && flags.NArg() == 0:
		return check(*root, *path, *since, out)
	case *since != "":
		return errUsage
	case args[0] == "skill" && flags.NArg() <= 1:
		text, err := Skill(flags.Arg(0))
		fmt.Fprint(out, text)
		return err
	case args[0] == "draft" && flags.NArg() == 1:
		// A project without a norm, or with a norm that has no terms yet, gets a draft of everything.
		norm, err := Load(*root, *path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, errNoTerms) {
			return err
		}
		text, err := Draft(norm, os.DirFS(*root), filepath.ToSlash(flags.Arg(0)))
		fmt.Fprint(out, text)
		return err
	case args[0] == "tag" && flags.NArg() >= 2:
		norm, err := Load(*root, *path)
		if err != nil {
			return err
		}
		changed, err := Tag(norm, *root, flags.Arg(0), flags.Args()[1:])
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "%s is new in the names of %d tests\n", flags.Arg(0), changed)
		return nil
	case args[0] == "context":
		return printContext(*root, *path, flags.Args(), out)
	case args[0] == "transitions" && flags.NArg() == 1:
		return printTransitions(*root, *path, flags.Arg(0), out)
	case args[0] == "chart" && flags.NArg() == 1:
		return printChart(*root, *path, flags.Arg(0), out)
	}

	return errUsage
}

func check(root, path, since string, out io.Writer) error {
	norm, err := Load(root, path)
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

	if changed != nil {
		rules, err := ChangedRules(norm, os.DirFS(root), slices.Collect(maps.Keys(changed)))
		if err != nil {
			return err
		}
		fmt.Fprint(out, rules)
	}

	notes, modelProblems, err := CheckModels(norm, root, os.DirFS(root))
	if err != nil {
		return err
	}
	for _, note := range notes {
		fmt.Fprintln(out, note)
	}

	problems := slices.Concat(CheckModel(norm), projectProblems, modelProblems)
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

// printContext prints the map, or each of the names. A name without an answer does not hide the others.
func printContext(root, path string, names []string, out io.Writer) error {
	norm, err := Load(root, path)
	if err != nil {
		return err
	}
	if len(names) == 0 {
		fmt.Fprint(out, Map(norm))
		return nil
	}

	var failed []error
	printed := false
	for _, name := range names {
		var text strings.Builder
		if err := printOne(norm, os.DirFS(root), name, &text); err != nil {
			failed = append(failed, err)
			continue
		}
		if printed {
			fmt.Fprintln(out)
		}
		fmt.Fprint(out, text.String())
		printed = true
	}

	return errors.Join(failed...)
}

func printOne(norm Norm, project fs.FS, name string, out io.Writer) error {
	if id := strings.ToUpper(name); norm.Rules[id].Text != "" {
		named, _, _, err := readTests(norm, newRuleIDs(norm), project)
		if err != nil {
			return err
		}
		models, _, err := readModels(norm, project)
		if err != nil {
			return err
		}
		fmt.Fprint(out, RuleContext(norm, named, models, id))
		return nil
	}
	term, err := norm.Find(name)
	if err != nil {
		if topic, ok := norm.topic(name); ok {
			fmt.Fprint(out, TopicContext(norm, topic))
			return nil
		}
		if under := norm.rulesUnder(name); len(under) > 0 {
			fmt.Fprintf(out, "# %s\n\nNo rule has this ID. These rules begin with it.\n\n%s", strings.ToUpper(name), ruleList(norm, under))
			return nil
		}
		place := filepath.ToSlash(filepath.Clean(name))
		if _, missing := fs.Stat(project, place); missing != nil {
			if found := Search(norm, name); found != "" && !errors.Is(err, errBanned) {
				fmt.Fprint(out, found)
				return nil
			}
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

func printTransitions(root, path, name string, out io.Writer) error {
	term, l, err := lifecycleOf(root, path, name)
	if err != nil {
		return err
	}
	transitions, err := l.Transitions()
	if err != nil {
		return fmt.Errorf("term %q: lifecycle: %w", term, err)
	}

	return json.NewEncoder(out).Encode(transitions)
}

func printChart(root, path, name string, out io.Writer) error {
	term, l, err := lifecycleOf(root, path, name)
	if err != nil {
		return err
	}
	chart, err := l.Chart()
	if err != nil {
		return fmt.Errorf("term %q: lifecycle: %w", term, err)
	}
	fmt.Fprint(out, chart)

	return nil
}

// lifecycleOf loads the norm and gives the lifecycle of the term with this name.
func lifecycleOf(root, path, name string) (string, *Lifecycle, error) {
	norm, err := Load(root, path)
	if err != nil {
		return "", nil, err
	}
	term, err := norm.Find(name)
	if err != nil {
		return "", nil, err
	}
	l := norm.Terms[term].Lifecycle
	if l == nil {
		return "", nil, fmt.Errorf("term %q has no lifecycle", term)
	}

	return term, l, nil
}
