package main

import (
	"fmt"
	"io/fs"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
)

var (
	invariantID = regexp.MustCompile(`^[A-Z]{2,}-\d+(\.\d+)*$`)
	counts      = []string{"1", "0..1", "0..n", "1..n"}
)

// CheckModel finds the contradictions inside the norm itself.
func CheckModel(norm Norm) []string {
	var problems []string
	report := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf(format, args...))
	}

	// owner maps a lowercase name to the term that claims it, as its name or as a banned word.
	owner := map[string]string{}
	for _, name := range sortedKeys(norm.Terms) {
		if other, taken := owner[strings.ToLower(name)]; taken {
			report("term %q: differs from %q only by case", name, other)
		}
		owner[strings.ToLower(name)] = name
	}

	for _, name := range sortedKeys(norm.Terms) {
		t := norm.Terms[name]
		if strings.TrimSpace(t.Is) == "" {
			report("term %q: no definition", name)
		}

		for _, word := range t.Banned {
			key := strings.ToLower(strings.TrimSpace(word))
			if key == "" {
				report("term %q: empty banned word", name)
				continue
			}
			if other, taken := owner[key]; taken {
				report("term %q: banned word %q already belongs to %q", name, word, other)
			}
			owner[key] = name
		}

		for _, link := range sortedKeys(t.Links) {
			l := t.Links[link]
			if _, ok := norm.Terms[l.To]; !ok {
				report("term %q: link %q goes to unknown term %q", name, link, l.To)
			}
			if !slices.Contains(counts, l.Count) {
				report("term %q: link %q has count %q, want one of %s", name, link, l.Count, strings.Join(counts, ", "))
			}
		}
	}

	checkAbout := func(what string, about []string) {
		if len(about) == 0 {
			report("%s: about no term", what)
		}
		for _, term := range about {
			if _, ok := norm.Terms[term]; !ok {
				report("%s: about unknown term %q", what, term)
			}
		}
	}
	for _, name := range sortedKeys(norm.Lifecycles) {
		l := norm.Lifecycles[name]
		if strings.TrimSpace(name) == "" {
			report("lifecycle %q: no name", name)
		}
		checkAbout(fmt.Sprintf("lifecycle %q", name), l.About)
		for _, id := range sortedKeys(l.Never) {
			if _, ok := norm.Invariants[id]; !ok {
				report("lifecycle %q: never names unknown invariant %s", name, id)
			}
		}
		for _, p := range l.check() {
			report("lifecycle %q: %s", name, p)
		}
	}

	for _, id := range sortedKeys(norm.Invariants) {
		if !invariantID.MatchString(id) {
			report("invariant %q: ID must look like ABC-1", id)
		}
		checkAbout("invariant "+id, norm.Invariants[id].About)
	}

	return problems
}

// CheckProject compares the norm with the documents, the tests and the code of the project.
// index is nil when the norm names no index.
func CheckProject(norm Norm, project fs.FS, index *Index) ([]string, error) {
	docs, err := readDocs(norm, project)
	if err != nil {
		return nil, err
	}
	tests, err := expand(project, "tests", norm.Tests)
	if err != nil {
		return nil, err
	}

	words, problems := newVocabulary(norm)
	for _, name := range sortedKeys(norm.Terms) {
		problems = append(problems, words.check("", fmt.Sprintf("term %q", name), norm.Terms[name].Is)...)
	}
	for _, name := range sortedKeys(norm.Lifecycles) {
		where := fmt.Sprintf("lifecycle %q", name)
		problems = append(problems, words.check("", where, name)...)
		for _, word := range norm.Lifecycles[name].words() {
			problems = append(problems, words.check("", fmt.Sprintf("%s: %q", where, word), word)...)
		}
	}
	for _, line := range docs {
		problems = append(problems, words.check(line.File, fmt.Sprintf("%s:%d", line.File, line.Number), line.Text)...)
	}

	problems = append(problems, checkRules(norm, docs)...)
	testProblems, err := checkTests(norm, project, tests)
	if err != nil {
		return nil, err
	}
	problems = append(problems, testProblems...)
	problems = append(problems, checkCode(norm, index, words)...)

	return append(problems, words.unused()...), nil
}

// checkRules compares the invariants with the rules that the documents state.
func checkRules(norm Norm, docs []docLine) []string {
	ours := map[string]bool{}
	for id := range norm.Invariants {
		ours[idPrefix(id)] = true
	}

	var problems []string
	stated := map[string]docLine{}
	for _, line := range docs {
		id, _, ok := line.rule()
		if !ok || !ours[idPrefix(id)] {
			continue
		}
		if first, twice := stated[id]; twice {
			problems = append(problems, fmt.Sprintf("%s:%d: states %s again, first at %s:%d", line.File, line.Number, id, first.File, first.Number))
			continue
		}
		stated[id] = line
		if _, known := norm.Invariants[id]; !known {
			problems = append(problems, fmt.Sprintf("%s:%d: rule %s is not in the norm", line.File, line.Number, id))
		}
	}

	for _, id := range sortedKeys(norm.Invariants) {
		if _, ok := stated[id]; !ok {
			problems = append(problems, fmt.Sprintf("invariant %s: no document states it", id))
		}
	}

	return problems
}

// checkCode checks that each symbol of a term exists, and looks for banned words in the names and
// the comments of the code.
func checkCode(norm Norm, index *Index, words *vocabulary) []string {
	var problems []string
	for _, name := range sortedKeys(norm.Terms) {
		for _, ref := range norm.Terms[name].Code {
			if index == nil {
				problems = append(problems, fmt.Sprintf("term %q: names code %s, but the norm has no index", name, ref))
			} else if len(index.Find(ref)) == 0 {
				problems = append(problems, fmt.Sprintf("term %q: no code %s", name, ref))
			}
		}
	}
	if index == nil {
		return problems
	}

	for _, s := range index.Symbols {
		where := fmt.Sprintf("%s:%d: name %s", s.File, s.Line, s.Name)
		problems = append(problems, words.check(s.File, where, splitName(s.Own))...)
		where = fmt.Sprintf("%s:%d: comment of %s", s.File, s.Line, s.Name)
		problems = append(problems, words.check(s.File, where, s.Comment)...)
	}

	return problems
}

func idPrefix(id string) string {
	prefix, _, _ := strings.Cut(id, "-")

	return prefix
}

// expand resolves globs to files. A glob without a match is an error: the check would pass on nothing.
func expand(project fs.FS, field string, globs []string) ([]string, error) {
	var files []string
	for _, glob := range globs {
		found, err := doublestar.Glob(project, glob, doublestar.WithFilesOnly(), doublestar.WithFailOnIOErrors())
		if err != nil {
			return nil, fmt.Errorf("%s: %q: %w", field, glob, err)
		}
		if len(found) == 0 {
			return nil, fmt.Errorf("%s: %q matches no file", field, glob)
		}
		files = append(files, found...)
	}
	slices.Sort(files)

	return slices.Compact(files), nil
}

// checkTests links invariants and tests by ID, and lifecycles and tests by the quoted name. A link
// proves that a test names the rule or the lifecycle, not that it checks it.
func checkTests(norm Norm, project fs.FS, tests []string) ([]string, error) {
	prefixes := map[string]bool{}
	for id := range norm.Invariants {
		prefixes[regexp.QuoteMeta(idPrefix(id))] = true
	}
	ids := regexp.MustCompile(`\b(?:` + strings.Join(sortedKeys(prefixes), "|") + `)-\d+(?:\.\d+)*\b`)

	var problems []string
	named, replayed := map[string]bool{}, map[string]bool{}
	for _, file := range tests {
		data, err := fs.ReadFile(project, file)
		if err != nil {
			return nil, err
		}

		for name := range norm.Lifecycles {
			for _, quote := range []string{"\"", "'", "`"} {
				replayed[name] = replayed[name] || strings.Contains(string(data), quote+name+quote)
			}
		}
		if len(prefixes) == 0 {
			continue
		}
		for i, line := range strings.Split(string(data), "\n") {
			for _, id := range ids.FindAllString(line, -1) {
				named[id] = true
				if _, ok := norm.Invariants[id]; !ok {
					problems = append(problems, fmt.Sprintf("%s:%d: names unknown invariant %s", file, i+1, id))
				}
			}
		}
	}

	link := func(what string, named bool, untested string) {
		excused := strings.TrimSpace(untested) != ""
		if !named && !excused {
			problems = append(problems, what+": no test names it")
		}
		if named && excused {
			problems = append(problems, what+": marked untested, but a test names it")
		}
	}
	for _, id := range sortedKeys(norm.Invariants) {
		link("invariant "+id, named[id], norm.Invariants[id].Untested)
	}
	for _, name := range sortedKeys(norm.Lifecycles) {
		link(fmt.Sprintf("lifecycle %q", name), replayed[name], norm.Lifecycles[name].Untested)
	}

	return problems, nil
}

func sortedKeys[V any](m map[string]V) []string {
	return slices.Sorted(maps.Keys(m))
}
