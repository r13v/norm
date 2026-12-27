package main

import (
	"fmt"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
)

var (
	ruleID = regexp.MustCompile(`^[A-Z]{2,}-\d+(\.\d+)*$`)
	counts = []string{"1", "0..1", "0..n", "1..n"}
)

// ruleWords keeps a rule short enough to be one thing: a longer one is several.
const ruleWords = 60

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

		for _, word := range t.Avoid {
			switch {
			case strings.TrimSpace(word) == "":
				report("term %q: empty word to avoid", name)
			case owner[strings.ToLower(word)] == name:
				report("term %q: avoid %q is its own name or banned word", name, word)
			}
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

	lives := map[string]life{}
	for _, name := range sortedKeys(norm.Terms) {
		if l := norm.Terms[name].Lifecycle; l != nil {
			found, broken := l.check()
			lives[name] = found
			for _, p := range broken {
				report("term %q: lifecycle: %s", name, p)
			}
		}
	}

	for _, id := range sortedIDs(norm.Rules) {
		rule := norm.Rules[id]
		if !ruleID.MatchString(id) {
			report("rule %q: ID must look like ABC-1", id)
		}
		if strings.TrimSpace(rule.Text) == "" {
			report("rule %s: no text", id)
		}
		if n := len(strings.Fields(rule.Text)); n > ruleWords {
			report("rule %s: %d words, at most %d: split it", id, n, ruleWords)
		}
		for _, term := range rule.About {
			if _, ok := norm.Terms[term]; !ok {
				report("rule %s: about unknown term %q", id, term)
			}
		}

		if rule.Never != nil && len(rule.Never) != 1 {
			report("rule %s: never names %d terms, want one", id, len(rule.Never))
			continue
		}
		for term, condition := range rule.Never {
			l := norm.Terms[term].Lifecycle
			if l == nil {
				report("rule %s: never names %q, which has no lifecycle", id, term)
				continue
			}
			if len(lives[term].states) == 0 {
				continue // The lifecycle is reported already.
			}
			mistakes := l.checkCondition(condition)
			for _, p := range mistakes {
				report("rule %s: never: %s", id, p)
			}
			if path := lives[term].pathTo(condition); len(mistakes) == 0 && path != "" {
				report("rule %s breaks: %s", id, path)
			}
		}
	}

	return problems
}

// CheckProject compares the norm with the documents, the tests and the code of the project.
// Banned words in the documents and the code count only
// on the changed lines.
func CheckProject(norm Norm, project fs.FS, changed changedLines) ([]string, error) {
	index, err := BuildIndex(norm, project)
	if err != nil {
		return nil, err
	}
	docs, err := readDocs(norm, project)
	if err != nil {
		return nil, err
	}

	words, problems := newVocabulary(norm)
	for _, name := range sortedKeys(norm.Terms) {
		t := norm.Terms[name]
		problems = append(problems, words.check("", fmt.Sprintf("term %q", name), t.Is)...)
		if t.Lifecycle == nil {
			continue
		}
		for _, word := range t.Lifecycle.words() {
			problems = append(problems, words.check("", fmt.Sprintf("term %q: lifecycle: %q", name, word), word)...)
		}
	}
	for _, topic := range norm.Topics {
		problems = append(problems, words.check("", fmt.Sprintf("topic %q", topic.Name), topic.Is)...)
	}
	for _, id := range sortedIDs(norm.Rules) {
		problems = append(problems, words.check("", "rule "+id, norm.Rules[id].Text)...)
	}
	for _, line := range docs {
		// An unchanged line is checked too: an exception that it needs is in use.
		found := words.check(line.File, fmt.Sprintf("%s:%d", line.File, line.Number), line.Text)
		if changed.has(line.File, line.Number, line.Number) {
			problems = append(problems, found...)
		}
	}

	ids := newRuleIDs(norm)
	problems = append(problems, checkMentions(norm, ids, docs)...)
	testProblems, err := checkTests(norm, ids, project)
	if err != nil {
		return nil, err
	}
	problems = append(problems, testProblems...)
	problems = append(problems, checkCode(norm, index, words, changed)...)

	return append(problems, words.unused()...), nil
}

// ruleIDs finds rule IDs in a text. Only the prefixes of the norm count, so "UTF-8" is no rule.
type ruleIDs struct {
	norm    Norm
	pattern *regexp.Regexp
}

func newRuleIDs(norm Norm) ruleIDs {
	prefixes := map[string]bool{}
	for id := range norm.Rules {
		prefix, _, _ := strings.Cut(id, "-")
		prefixes[regexp.QuoteMeta(prefix)] = true
	}
	if len(prefixes) == 0 {
		return ruleIDs{norm: norm}
	}

	return ruleIDs{norm, regexp.MustCompile(`\b(?:` + strings.Join(sortedKeys(prefixes), "|") + `)-\d+(?:\.\d+)*\b`)}
}

// at gives the start and the end of each ID.
func (r ruleIDs) at(text string) [][]int {
	if r.pattern == nil {
		return nil
	}

	return r.pattern.FindAllStringIndex(text, -1)
}

// unknown reports the IDs that the norm does not have.
func (r ruleIDs) unknown(where, text string) []string {
	var problems []string
	for _, at := range r.at(text) {
		id := text[at[0]:at[1]]
		if _, ok := r.norm.Rules[id]; !ok {
			problems = append(problems, fmt.Sprintf("%s: names unknown rule %s", where, id))
		}
	}

	return problems
}

// checkMentions checks the rule IDs in the rules and in the documents. The norm is the only place
// that states rules, so a document must not state one, known or not.
func checkMentions(norm Norm, ids ruleIDs, docs []docLine) []string {
	var problems []string
	for _, id := range sortedIDs(norm.Rules) {
		problems = append(problems, ids.unknown("rule "+id, norm.Rules[id].Text)...)
	}
	for _, line := range docs {
		where := fmt.Sprintf("%s:%d", line.File, line.Number)
		if m := ruleLine.FindStringSubmatch(line.Text); m != nil {
			problem := "%s: states %s, whose text is in the norm"
			if _, ok := norm.Rules[m[1]]; !ok {
				problem = "%s: states %s, which belongs in the norm"
			}
			problems = append(problems, fmt.Sprintf(problem, where, m[1]))
			continue
		}
		problems = append(problems, ids.unknown(where, line.Text)...)
	}

	return problems
}

// checkCode checks that each symbol of a term exists, and looks for banned words in the names and
// the comments of the code.
func checkCode(norm Norm, index *Index, words *vocabulary, changed changedLines) []string {
	var problems []string
	for _, name := range sortedKeys(norm.Terms) {
		for _, ref := range norm.Terms[name].Code {
			if index == nil {
				problems = append(problems, fmt.Sprintf("term %q: names code %s, but the norm has no `code`", name, ref))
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
		found := words.check(s.File, where, splitName(s.Own))
		if changed.has(s.File, s.Line, s.Line) {
			problems = append(problems, found...)
		}
		for _, c := range s.Comments {
			found = words.check(s.File, fmt.Sprintf("%s:%d: comment of %s", s.File, c.First, s.Name), c.Text)
			if changed.has(s.File, c.First, c.Last) {
				problems = append(problems, found...)
			}
		}
	}

	return problems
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

// testNames are the places where the tests name a rule, such as "src/a.test.ts:12", by its ID.
type testNames map[string][]testPlace

// offTest stands before the ID of a rule for the tests that name it and do not run.
const offTest = "off "

type testPlace struct {
	File string
	Line int
}

func (p testPlace) String() string { return fmt.Sprintf("%s:%d", p.File, p.Line) }

// readTests finds the rules that the tests name. A TypeScript test that does not run, such as
// `it.skip`, is under "off " and its ID. The problems are about the names, not the rules.
func readTests(norm Norm, ids ruleIDs, project fs.FS) (named testNames, files map[string]bool, problems []string, err error) {
	named, files = testNames{}, map[string]bool{}
	for _, suite := range norm.Tests {
		mark, err := regexp.Compile(suite.Mark)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("tests: %q: mark: %w", suite.Files, err)
		}
		found, err := expand(project, "tests", []string{suite.Files})
		if err != nil {
			return nil, nil, nil, err
		}

		marked := false
		for _, file := range found {
			data, err := fs.ReadFile(project, file)
			if err != nil {
				return nil, nil, nil, err
			}

			text := string(data)
			var off []title
			if strings.Contains(path.Ext(file), "ts") {
				titles, err := readTitles(project, file)
				if err != nil {
					return nil, nil, nil, err
				}
				off = slices.DeleteFunc(titles, func(t title) bool { return !t.off })
			}
			places := [][]int{{0, len(text)}}
			if suite.Mark != "" {
				places = mark.FindAllStringIndex(text, -1)
			}
			for _, place := range places {
				for _, at := range ids.at(text[place[0]:place[1]]) {
					start, end := place[0]+at[0], place[0]+at[1]
					where := testPlace{file, 1 + strings.Count(text[:start], "\n")}
					marked = true
					id := text[start:end]
					if slices.ContainsFunc(off, func(t title) bool { return t.line <= where.Line && where.Line <= t.last }) {
						id = offTest + id
					}
					if !slices.Contains(named[id], where) {
						named[id] = append(named[id], where)
					}
				}
			}

			// A file of two suites is read twice, but its unknown rules are reported once.
			if files[file] {
				continue
			}
			files[file] = true
			for i, line := range strings.Split(text, "\n") {
				problems = append(problems, ids.unknown(fmt.Sprintf("%s:%d", file, i+1), line)...)
			}
		}
		if suite.Mark != "" && !marked {
			problems = append(problems, fmt.Sprintf("tests %q: the mark finds no rule", suite.Files))
		}
	}

	return named, files, problems, nil
}

// checkTests links rules and tests by ID, and a lifecycle with the test file that it names. A link
// proves that a test names the thing, not that it checks it.
func checkTests(norm Norm, ids ruleIDs, project fs.FS) ([]string, error) {
	named, tests, problems, err := readTests(norm, ids, project)
	if err != nil {
		return nil, err
	}

	for _, id := range sortedIDs(norm.Rules) {
		excused := strings.TrimSpace(norm.Rules[id].Untested) != ""
		switch {
		case len(named[id]) == 0 && !excused && len(named[offTest+id]) > 0:
			problems = append(problems, fmt.Sprintf("rule %s: only a test that does not run names it, at %s", id, named[offTest+id][0]))
		case len(named[id]) == 0 && !excused:
			problems = append(problems, "rule "+id+": no test names it")
		}
		if len(named[id]) > 0 && excused {
			problems = append(problems, "rule "+id+": marked untested, but a test names it")
		}
	}
	for _, name := range sortedKeys(norm.Terms) {
		l := norm.Terms[name].Lifecycle
		if l == nil {
			continue
		}
		excused := strings.TrimSpace(l.Untested) != ""
		problem := ""
		switch {
		case l.Replay == "" && !excused:
			problem = "no replay test"
		case l.Replay != "" && excused:
			problem = "marked untested, but has a replay test"
		case l.Replay != "" && !tests[l.Replay]:
			problem = fmt.Sprintf("replay %q is not one of the tests", l.Replay)
		}
		if problem != "" {
			problems = append(problems, fmt.Sprintf("term %q: lifecycle: %s", name, problem))
		}
	}

	return problems, nil
}

func sortedKeys[V any](m map[string]V) []string {
	return slices.Sorted(maps.Keys(m))
}
