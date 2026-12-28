package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/taigrr/goat"
	"github.com/taigrr/goat/cfg"
)

// maxModelStates keeps a check of the norm fast. Small constants find most mistakes.
const maxModelStates = 1_000_000

// model is a TLA+ module and the rules that its definitions state.
type model struct {
	file string
	// rules maps an invariant or a property to the IDs in the comment above it.
	rules map[string][]string
	lines map[string]int
}

// modelMark is a rule that a model checks, as "[ORD-1]". An ID without brackets is only a mention.
var modelMark = regexp.MustCompile(`\[([A-Z]{2,}-\d+(?:\.\d+)*)\]`)

// readModels finds the rules that the models state. The problems are about the names, not the rules.
func readModels(norm Norm, project fs.FS) ([]model, []string, error) {
	files, err := expand(project, "models", norm.Models)
	if err != nil {
		return nil, nil, err
	}

	var models []model
	var problems []string
	ids := newRuleIDs(norm)
	for _, file := range files {
		data, err := fs.ReadFile(project, file)
		if err != nil {
			return nil, nil, err
		}
		text := string(data)
		module, err := goat.Parse(text)
		if syntax, ok := errors.AsType[*goat.SyntaxError](err); ok {
			problems = append(problems, fmt.Sprintf("%s:%d: %s", file, syntax.Line, syntax.Message))
			continue
		}
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", file, err))
			continue
		}
		data, err = fs.ReadFile(project, strings.TrimSuffix(file, ".tla")+".cfg")
		if err != nil {
			return nil, nil, fmt.Errorf("models: %s needs a .cfg beside it: %w", file, err)
		}
		config, err := cfg.Parse(string(data))
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: .cfg: %v", file, err))
			continue
		}

		m := model{file: file, rules: map[string][]string{}, lines: map[string]int{}}
		defined := map[int]string{}
		for _, d := range module.Definitions {
			defined[d.Line] = d.Name
		}
		checked := slices.Concat(config.Invariants, config.Properties)
		lines := strings.Split(text, "\n")
		named := false
		for i, line := range lines {
			// Outside a comment, "f[MAX-1]" is a value.
			_, comment, _ := strings.Cut(line, `\*`)
			where := fmt.Sprintf("%s:%d", file, i+1)
			problems = append(problems, ids.unknown(where, comment)...)
			for _, mark := range modelMark.FindAllStringSubmatch(comment, -1) {
				named = true
				if _, ok := norm.Rules[mark[1]]; !ok {
					continue
				}
				// The definition is under the comment, which can have several lines.
				at := i
				for at < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[at]), `\*`) {
					at++
				}
				name := defined[at+1]
				switch {
				case at == i || name == "":
					problems = append(problems, fmt.Sprintf(`%s: put [%s] into a \* comment right above a definition`, where, mark[1]))
				case !slices.Contains(checked, name):
					problems = append(problems, fmt.Sprintf("%s: %s states %s, but the .cfg does not check it", where, name, mark[1]))
				default:
					m.rules[name] = append(m.rules[name], mark[1])
					m.lines[name] = at + 1
				}
			}
		}
		if !named {
			problems = append(problems, file+": names no rule")
		}
		models = append(models, m)
	}

	return models, problems, nil
}

// CheckModels tries every state of each model. The notes say how much it tried: a model that
// allows almost nothing holds too.
func CheckModels(norm Norm, root string, project fs.FS) (notes, problems []string, err error) {
	models, problems, err := readModels(norm, project)
	if err != nil {
		return nil, nil, err
	}
	for _, m := range models {
		found, err := goat.Check(context.Background(), goat.Options{
			Spec:      filepath.Join(root, filepath.FromSlash(m.file)),
			Workers:   runtime.NumCPU(),
			Sandbox:   true, // A model must not run commands or write files.
			MaxStates: maxModelStates,
		})
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", m.file, err)
		}
		if found.Status == goat.StatusOK {
			notes = append(notes, fmt.Sprintf("%s holds in all %d states", m.file, found.Distinct))
			continue
		}
		problems = append(problems, m.problem(found))
	}

	return notes, problems, nil
}

// problem explains why a model does not hold.
func (m model) problem(found *goat.Result) string {
	switch found.Status {
	case goat.StatusInvariant, goat.StatusInvariantInit, goat.StatusActionProperty, goat.StatusLiveness:
		text := fmt.Sprintf("%s: %s breaks:", m.file, found.Name)
		if ids := m.rules[found.Name]; len(ids) > 0 {
			text = fmt.Sprintf("rule %s breaks in %s:%d, %s:", strings.Join(ids, ", "), m.file, m.lines[found.Name], found.Name)
		}
		return text + steps(found)
	case goat.StatusDeadlock:
		return m.file + ": no step is possible after the last one. If the model can stop there, add CHECK_DEADLOCK FALSE to the .cfg:" + steps(found)
	case goat.StatusStateLimit:
		return fmt.Sprintf("%s: more than %d states, make its constants smaller", m.file, maxModelStates)
	}

	return fmt.Sprintf("%s: %s", m.file, strings.TrimSpace(cmp.Or(found.Message, found.Status))) + steps(found)
}

// steps lists the way to a broken state: each action with the variables that it changed.
func steps(found *goat.Result) string {
	var b strings.Builder
	before := map[string]string{}
	for i, step := range found.Trace {
		var changes []string
		for _, name := range sortedKeys(step.State) {
			if step.State[name] != before[name] {
				changes = append(changes, name+" = "+strings.Join(strings.Fields(step.State[name]), " "))
			}
		}
		if len(changes) == 0 {
			changes = []string{"nothing changes"}
		}
		fmt.Fprintf(&b, "\n  %d. %s: %s", i+1, cmp.Or(step.Action, "start"), strings.Join(changes, ", "))
		before = maps.Clone(step.State)
	}
	if found.LoopTo != nil {
		if *found.LoopTo < 0 {
			b.WriteString("\n  then nothing more happens")
		} else {
			fmt.Fprintf(&b, "\n  then again from step %d, forever", *found.LoopTo+1)
		}
	}

	return b.String()
}
