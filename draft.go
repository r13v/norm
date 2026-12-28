package main

import (
	"bytes"
	"cmp"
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
	// end is the place in the file where the name ends.
	end int
	// last is the line where the name ends. off marks a test that does not run.
	last int
	off  bool
	// comment starts a comment in a language where the name of a test is the name of a function.
	// There the ID of a rule stands in a comment at the end of the line of the name: note is that
	// line, and end is its end.
	comment, note string
}

// sameStart is how many tests of a group must start with the same words to become one rule.
const sameStart, startWords = 3, 3

// Draft proposes a topic from the tests under a folder: a rule for each test, and a term for each
// definition of the folder that a test and other code use. Tests of one group that start with the
// same words become one rule. It leaves out what the norm has: a test that names a rule, and a
// definition that is the code of a term. At the end it lists the functions and methods of the folder
// that no test calls. It checks nothing, and a person writes what each term is.
func Draft(norm Norm, project fs.FS, dir string) (string, error) {
	dir = path.Clean(dir)
	var code, tests, all, allTests []string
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
			allTests = append(allTests, file)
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
		titles = slices.DeleteFunc(titles, func(t title) bool { return !t.off && len(ids.at(t.full(t.text)+" "+t.note)) > 0 })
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

	index, err := indexOfFiles(project, all, allTests)
	if err != nil {
		return "", err
	}
	refs := map[string][]string{}
	for _, file := range code {
		// A function is no thing of the product, whatever its name looks like.
		functions, err := readCallables(project, file)
		if err != nil {
			return "", err
		}
		for _, s := range index.files[file].symbols {
			if slices.ContainsFunc(functions, func(c callable) bool { return c.owner == "" && c.name == s.Name }) {
				continue
			}
			// A definition that only tests use is no term.
			if s.Name == s.Own && tested[s.Own] && typeName(s.Own) && len(usersOf(index, file, s.Own, false)) > 0 {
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

	uncalled, err := uncalled(project, index, code, tests)
	if err != nil {
		return "", err
	}
	if number == first && len(refs) == 0 {
		return fmt.Sprintf("Each test under %s names a rule, and the norm has each definition that they use.\n", dir) + uncalled, nil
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

	return out.String() + uncalled, nil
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
				*into = append(*into, title{group: group, text: words, line: line(first.StartPoint()), end: int(first.EndByte()) - 1, last: line(first.EndPoint()), off: insideOff})
				continue
			}
			inside = title{group: group}.full(words)
		case "class_definition":
			// A Python class of tests is a group: "TestClosing" gives "Closing".
			if after, ok := strings.CutPrefix(r.textOf(r.field(child, "name")), "Test"); ok && after != "" {
				inside = title{group: group}.full(splitName(after))
			}
		case "function_declaration", "function_definition":
			name := r.field(child, "name")
			words := r.textOf(name)
			start := 1 + bytes.LastIndexByte(r.text[:name.StartByte()], '\n')
			end := len(r.text)
			if n := bytes.IndexByte(r.text[start:], '\n'); n >= 0 {
				end = start + n
			}
			end = start + len(bytes.TrimRight(r.text[start:end], " \t\r"))
			t := title{group: group, line: line(name.StartPoint()), end: end, note: string(r.text[start:end])}
			if after, ok := strings.CutPrefix(words, "Test"); ok && path.Ext(r.file) == ".go" {
				t.text, t.comment = splitName(after), "//"
				*into = append(*into, t)
			} else if after, ok := strings.CutPrefix(words, "test_"); ok && path.Ext(r.file) == ".py" {
				t.text, t.comment = splitName(after), "#"
				*into = append(*into, t)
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
			}
			t := titles[at]
			named := t.text + " " + t.note
			if slices.ContainsFunc(ids.at(named), func(at2 []int) bool { return named[at2[0]:at2[1]] == id }) {
				continue
			}
			mark := " [" + id + "]"
			if t.comment != "" && !strings.Contains(t.note, t.comment) {
				mark = " " + t.comment + mark
				// Python style wants two spaces before a comment.
				if t.comment == "#" {
					mark = " " + mark
				}
			}
			text = slices.Concat(text[:t.end], []byte(mark), text[t.end:])
			changed++
		}
		if err := os.WriteFile(filepath.Join(root, file), text, 0o644); err != nil {
			return changed, err
		}
	}

	return changed, nil
}

// usersOf gives the files that use a top-level name of a file: the tests, or the other code.
func usersOf(index *Index, file, name string, tests bool) []string {
	var users []string
	for user := range index.UsedIn(file, name) {
		if testFile.MatchString(path.Base(user)) == tests {
			users = append(users, user)
		}
	}
	slices.Sort(users)

	return users
}

// callable is a function that other files can call, or such a method of a type.
type callable struct {
	owner, name string
	line        int
}

// uncalled lists the functions and methods that other code uses and no test calls: a function that no
// test uses, and a method whose name is in no test of the folder and in no test that uses its type.
func uncalled(project fs.FS, index *Index, code, tests []string) (string, error) {
	texts := map[string]string{}
	names := func(file, name string) (bool, error) {
		if _, ok := texts[file]; !ok {
			data, err := fs.ReadFile(project, file)
			if err != nil {
				return false, err
			}
			texts[file] = string(data)
		}

		return strings.Contains(texts[file], name) && len(findWord(wordPattern(name), texts[file])) > 0, nil
	}
	// users keeps the tests and the other code that use a top-level name of a file.
	type users struct{ tests, code []string }
	known := map[place]users{}
	usersOf := func(file, name string) users {
		if _, ok := known[place{file, name}]; !ok {
			known[place{file, name}] = users{usersOf(index, file, name, true), usersOf(index, file, name, false)}
		}

		return known[place{file, name}]
	}

	// owners keeps the types that have a method of a name.
	callables, owners := map[string][]callable{}, map[string][]place{}
	for _, file := range code {
		found, err := readCallables(project, file)
		if err != nil {
			return "", err
		}
		callables[file] = found
		for _, c := range found {
			if c.owner != "" {
				owners[c.name] = append(owners[c.name], place{file, c.owner})
			}
		}
	}
	// ofAnother is true for a test that uses another type with a method of this name:
	// the name in it tells nothing about this type.
	ofAnother := func(test string, c callable, file string) bool {
		for _, other := range owners[c.name] {
			if other != (place{file, c.owner}) && slices.Contains(usersOf(other.file, other.name).tests, test) {
				return true
			}
		}

		return false
	}

	var out strings.Builder
	for _, file := range code {
	next:
		for _, c := range callables[file] {
			// Only what other code uses counts: the rest is a part of the tests, or of this file alone.
			if len(usersOf(file, cmp.Or(c.owner, c.name)).code) == 0 {
				continue
			}
			if c.owner == "" {
				if len(usersOf(file, c.name).tests) > 0 {
					continue
				}
			} else {
				own := usersOf(file, c.owner).tests
				for _, test := range slices.Concat(tests, own) {
					if !slices.Contains(own, test) && ofAnother(test, c, file) {
						continue
					}
					if ok, err := names(test, c.name); err != nil {
						return "", err
					} else if ok {
						continue next
					}
				}
			}
			if out.Len() == 0 {
				out.WriteString("# No test calls these. Another function that a test calls can still run them.\n")
			}
			fmt.Fprintf(&out, "#   %s:%d %s\n", file, c.line, strings.TrimPrefix(c.owner+"."+c.name, "."))
		}
	}

	return out.String(), nil
}

func readCallables(project fs.FS, file string) ([]callable, error) {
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

	var found []callable
	r.callables(tree.RootNode(), "", &found)

	return found, nil
}

// open is true for a name that other files can use by the rule of the language.
func (r *reader) open(n *sitter.Node, name string) bool {
	switch path.Ext(r.file) {
	case ".go":
		return unicode.IsUpper([]rune(name)[0])
	case ".py":
		return !strings.HasPrefix(name, "_")
	}
	for _, child := range n.Children() {
		if r.kind(child) == "accessibility_modifier" && r.textOf(child) != "public" {
			return false
		}
	}

	return name != "constructor" && !strings.HasPrefix(name, "#")
}

func (r *reader) callables(n *sitter.Node, owner string, into *[]callable) {
	for _, child := range n.Children() {
		kind := r.kind(child)
		if !child.IsNamed() || r.language.closed[kind] {
			continue
		}
		name := r.field(child, "name")
		inside := owner
		switch kind {
		case "function_declaration", "generator_function_declaration", "function_definition", "method_definition":
			if words := r.textOf(name); r.open(child, words) && (owner != "" || kind != "method_definition") {
				*into = append(*into, callable{owner, words, line(name.StartPoint())})
			}
			continue
		case "method_declaration":
			if words := r.textOf(name); r.open(child, words) {
				*into = append(*into, callable{r.receiver(child), words, line(name.StartPoint())})
			}
			continue
		case "variable_declarator", "public_field_definition":
			value := r.field(child, "value")
			if value == nil || (r.kind(value) != "arrow_function" && r.kind(value) != "function_expression") {
				continue
			}
			if words := r.textOf(name); name != nil && r.kind(name) != "object_pattern" && r.open(child, words) && (owner != "") == (kind == "public_field_definition") {
				*into = append(*into, callable{owner, words, line(name.StartPoint())})
			}
			continue
		case "class_declaration", "abstract_class_declaration", "class_definition":
			inside = r.textOf(name)
		case "statement_block", "block":
			// Only the body of a class is open: a function in a function is not.
			if owner == "" {
				continue
			}
		}
		r.callables(child, inside, into)
	}
}
