package main

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	sitter "github.com/odvcencio/gotreesitter"
)

var (
	testFile = regexp.MustCompile(`(\.(test|spec)\.[mc]?tsx?|_test\.go|_test\.py)$|^test_[^/]*\.py$`)
	// testCall is what TypeScript tests call to name a test or a group: `it`, `test.each`, `describe.skip`.
	testCall = regexp.MustCompile(`^[xf]?(describe|it|test)(\.\w+)*$`)
	// offCall is a test or a group that does not run: `xit`, `it.skip`, `test.todo`.
	offCall = regexp.MustCompile(`^x|\.(skip|todo)\b`)
)

// title is the name of one test and the names of its groups.
type title struct {
	group, text string
	line        int
	// end is the place in the file where the name ends, or 0 when the name is no text.
	end int
	// last is the line where the name ends. off marks a test that does not run.
	last int
	off  bool
}

// sameStart is how many tests of a group must start with the same words to become one rule.
const sameStart, startWords = 3, 3

// Draft proposes a topic from the tests under a folder: a rule for each test, and a term for each
// definition of the folder that a test and other code use. Tests of one group that start with the
// same words become one rule. It leaves out what the norm has: a test that names a rule, and a
// definition that is the code of a term. It checks nothing, and a person writes what each term is.
func Draft(norm Norm, project fs.FS, dir string) (string, error) {
	dir = path.Clean(dir)
	var code, tests, all []string
	err := fs.WalkDir(project, ".", func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := entry.Name()
		switch {
		case entry.IsDir() && file != "." && (strings.HasPrefix(name, ".") || name == "node_modules"):
			return fs.SkipDir
		case entry.IsDir() || languages[path.Ext(file)] == nil:
		case testFile.MatchString(name):
			if within(file, dir) {
				tests = append(tests, file)
			}
		default:
			if within(file, dir) {
				code = append(code, file)
			}
			all = append(all, file)
		}

		return nil
	})
	if err != nil {
		return "", err
	}
	if len(tests) == 0 {
		return "", fmt.Errorf("%s has no tests in %s", dir, strings.Join(sortedKeys(languages), ", "))
	}

	ids := newRuleIDs(norm)
	have := map[string]bool{}
	for _, term := range norm.Terms {
		for _, ref := range term.Code {
			have[ref] = true
		}
	}
	tested := map[string]bool{}
	var rules strings.Builder
	// The new IDs go on after the ones that the norm has with this prefix.
	prefix, number := idPrefix(path.Base(dir)), 0
	for id := range norm.Rules {
		var n int
		if _, err := fmt.Sscanf(id, prefix+"-%d", &n); err == nil {
			number = max(number, n)
		}
	}
	first := number
	for _, file := range tests {
		source, err := readSource(project, file)
		if err != nil {
			return "", err
		}
		for name := range source.names {
			tested[name] = true
		}
		titles, err := readTitles(project, file)
		if err != nil {
			return "", err
		}
		titles = slices.DeleteFunc(titles, func(t title) bool { return !t.off && len(ids.at(t.full(t.text))) > 0 })
		if len(titles) > 0 {
			fmt.Fprintf(&rules, "  # %s\n", file)
		}
		starts := map[string][]int{}
		ends := map[string][]string{}
		for _, t := range titles {
			starts[t.start()] = append(starts[t.start()], t.line)
			words := strings.Fields(t.text)
			ends[t.start()] = append(ends[t.start()], fmt.Sprintf("%s (line %d)", strings.Join(words[min(startWords, len(words)):], " "), t.line))
		}
		for _, t := range titles {
			lines := starts[t.start()]
			switch {
			case t.start() == "" || len(lines) < sameStart:
				number++
				fmt.Fprintf(&rules, "  %s-%d: %q # line %d\n", prefix, number, t.full(t.text), t.line)
			case lines[0] == t.line:
				number++
				fmt.Fprintf(&rules, "  %s-%d: %q # %d tests, lines %d to %d\n", prefix, number,
					t.full(strings.SplitN(t.start(), "\n", 2)[1]+" …"), len(lines), lines[0], lines[len(lines)-1])
				fmt.Fprintf(&rules, "  #   … %s\n", strings.Join(ends[t.start()], "; "))
			}
		}
	}

	// Only the code of the project is in the index, so a definition that only tests use has no users.
	index, err := indexOfFiles(project, all, nil)
	if err != nil {
		return "", err
	}
	refs := map[string][]string{}
	for _, file := range code {
		for _, s := range index.files[file].symbols {
			if s.Name == s.Own && tested[s.Own] && typeName(s.Own) && len(index.UsedIn(file, s.Own)) > 0 {
				ref := file + "#" + s.Name
				if have[ref] {
					continue
				}
				if term := splitName(s.Own); !slices.Contains(refs[term], ref) {
					refs[term] = append(refs[term], ref)
				}
			}
		}
	}

	if number == first && len(refs) == 0 {
		return fmt.Sprintf("Each test under %s names a rule, and the norm has each definition that they use.\n", dir), nil
	}
	var out strings.Builder
	fmt.Fprintf(&out, "# A draft from the tests under %s. Nothing in it is checked.\n", dir)
	if len(norm.Rules)+len(norm.Terms) > 0 {
		out.WriteString("# It leaves out the tests that name a rule of the norm, and the code of its terms.\n")
	}
	out.WriteString("# Join the lines that state one rule, write the rule in the words of the product, and give it your own number.\n")
	out.WriteString("# `norm tag ID FILE:LINE…` puts the ID into the names of its tests. A test that states no rule needs no ID.\n")
	if len(norm.Rules)+len(norm.Terms) == 0 {
		out.WriteString("is: \"\"\n")
	}
	if len(refs) > 0 {
		out.WriteString("terms:\n")
	}
	for _, term := range sortedKeys(refs) {
		fmt.Fprintf(&out, "  %s:\n    is: \"\"\n    code: [%s]\n", term, quoted(refs[term]))
	}
	if number > first {
		out.WriteString("rules:\n" + rules.String())
	}

	return out.String(), nil
}

// start is the group and the first words of the name, or nothing for a name that has no more words.
func (t title) start() string {
	words := strings.Fields(t.text)
	if len(words) <= startWords {
		return ""
	}

	return t.group + "\n" + strings.Join(words[:startWords], " ")
}

func (t title) full(text string) string {
	if t.group == "" {
		return text
	}

	return t.group + ": " + text
}

func quoted(words []string) string {
	parts := make([]string, len(words))
	for i, word := range words {
		parts[i] = fmt.Sprintf("%q", word)
	}

	return strings.Join(parts, ", ")
}

// typeName is true for "OrderLine" and false for "MAX_LINES" and "openOrder".
func typeName(name string) bool {
	runes := []rune(name)

	return unicode.IsUpper(runes[0]) && strings.IndexFunc(name, unicode.IsLower) > 0
}

// idPrefix turns "order" into "ORD" and "OrderLineItem" into "OLI".
func idPrefix(name string) string {
	words := strings.Fields(splitName(name))
	var prefix string
	switch len(words) {
	case 0:
		return "R"
	case 1:
		prefix = string([]rune(words[0])[:min(3, len([]rune(words[0])))])
	default:
		for _, word := range words[:min(4, len(words))] {
			prefix += string([]rune(word)[:1])
		}
	}

	return strings.ToUpper(prefix)
}

// readTitles gives the tests of a file in the order of their lines.
func readTitles(project fs.FS, file string) ([]title, error) {
	text, err := fs.ReadFile(project, file)
	if err != nil {
		return nil, err
	}
	l := languages[path.Ext(file)]
	r := &reader{source: &source{}, file: file, text: text, grammar: l.grammar(), language: l}
	tree, err := sitter.NewParser(r.grammar).Parse(text)
	if err != nil {
		return nil, err
	}
	defer tree.Release()

	var titles []title
	r.titles(tree.RootNode(), "", false, &titles)

	return titles, nil
}

func (r *reader) titles(n *sitter.Node, group string, off bool, into *[]title) {
	for _, child := range n.Children() {
		if !child.IsNamed() {
			continue
		}
		inside, insideOff := group, off
		switch r.kind(child) {
		case "call_expression":
			// `it.each(cases)("name", …)` calls the result of a call.
			function := r.field(child, "function")
			if function != nil && r.kind(function) == "call_expression" {
				function = r.field(function, "function")
			}
			name := r.textOf(function)
			arguments := r.field(child, "arguments")
			if !testCall.MatchString(name) || arguments == nil || arguments.NamedChildCount() == 0 {
				break
			}
			first := arguments.NamedChild(0)
			if kind := r.kind(first); kind != "string" && kind != "template_string" {
				break
			}
			words := strings.Join(strings.Fields(strings.Trim(r.textOf(first), "'\"`")), " ")
			insideOff = off || offCall.MatchString(name)
			if !strings.Contains(name, "describe") {
				*into = append(*into, title{group, words, line(first.StartPoint()), int(first.EndByte()) - 1, line(first.EndPoint()), insideOff})
				continue
			}
			inside = title{group: group}.full(words)
		case "function_declaration", "function_definition":
			name := r.field(child, "name")
			words := r.textOf(name)
			if after, ok := strings.CutPrefix(words, "Test"); ok && path.Ext(r.file) == ".go" {
				*into = append(*into, title{text: splitName(after), line: line(name.StartPoint())})
			} else if after, ok := strings.CutPrefix(words, "test_"); ok && path.Ext(r.file) == ".py" {
				*into = append(*into, title{text: splitName(after), line: line(name.StartPoint())})
			}
			continue
		}
		r.titles(child, inside, insideOff, into)
	}
}

// Tag puts the ID of a rule into the names of the tests at the places "file:line", and gives how many
// names it changed. A name that has the ID stays as it is.
func Tag(norm Norm, root, id string, places []string) (int, error) {
	if _, ok := norm.Rules[id]; !ok {
		return 0, fmt.Errorf("unknown rule %s", id)
	}
	lines := map[string][]int{}
	for _, p := range places {
		file, number, _ := strings.Cut(p, ":")
		n, err := strconv.Atoi(number)
		if err != nil || languages[path.Ext(file)] == nil {
			return 0, fmt.Errorf("%s: want a test file and a line, such as src/order.test.ts:12", p)
		}
		lines[path.Clean(filepath.ToSlash(file))] = append(lines[path.Clean(filepath.ToSlash(file))], n)
	}

	ids := newRuleIDs(norm)
	changed := 0
	for _, file := range sortedKeys(lines) {
		titles, err := readTitles(os.DirFS(root), file)
		if err != nil {
			return changed, err
		}
		text, err := os.ReadFile(filepath.Join(root, file))
		if err != nil {
			return changed, err
		}
		// From the end of the file, so that an insert does not move the places before it.
		slices.Sort(lines[file])
		for _, n := range slices.Backward(slices.Compact(lines[file])) {
			at := slices.IndexFunc(titles, func(t title) bool { return t.line == n })
			switch {
			case at < 0:
				return changed, fmt.Errorf("%s:%d: no test starts on this line", file, n)
			case titles[at].end == 0:
				return changed, fmt.Errorf("%s:%d: the name of this test is no text, write the ID yourself", file, n)
			case slices.ContainsFunc(ids.at(titles[at].text), func(at2 []int) bool { return titles[at].text[at2[0]:at2[1]] == id }):
				continue
			}
			text = slices.Concat(text[:titles[at].end], []byte(" ["+id+"]"), text[titles[at].end:])
			changed++
		}
		if err := os.WriteFile(filepath.Join(root, file), text, 0o644); err != nil {
			return changed, err
		}
	}

	return changed, nil
}
