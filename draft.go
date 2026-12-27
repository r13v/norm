package main

import (
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	sitter "github.com/odvcencio/gotreesitter"
)

var (
	testFile = regexp.MustCompile(`(\.(test|spec)\.[mc]?tsx?|_test\.go|_test\.py)$|^test_[^/]*\.py$`)
	// testCall is what TypeScript tests call to name a test or a group: `it`, `test.each`, `describe.skip`.
	testCall = regexp.MustCompile(`^(describe|it|test)(\.\w+)*$`)
)

// title is the name of one test, with the names of its groups before it.
type title struct {
	text string
	line int
}

// Draft proposes a topic from the tests under a folder: a rule for each test, and a term for each
// definition of the folder that a test uses. It checks nothing, and a person writes what each term is.
func Draft(project fs.FS, dir string) (string, error) {
	dir = path.Clean(dir)
	var code, tests []string
	err := fs.WalkDir(project, dir, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := entry.Name()
		switch {
		case entry.IsDir() && file != dir && (strings.HasPrefix(name, ".") || name == "node_modules"):
			return fs.SkipDir
		case entry.IsDir() || languages[path.Ext(file)] == nil:
		case testFile.MatchString(name):
			tests = append(tests, file)
		default:
			code = append(code, file)
		}

		return nil
	})
	if err != nil {
		return "", err
	}
	if len(tests) == 0 {
		return "", fmt.Errorf("%s has no tests in %s", dir, strings.Join(sortedKeys(languages), ", "))
	}

	used := map[string]bool{}
	var rules strings.Builder
	prefix, number := idPrefix(path.Base(dir)), 0
	for _, file := range tests {
		source, err := readSource(project, file)
		if err != nil {
			return "", err
		}
		for name := range source.names {
			used[name] = true
		}
		titles, err := readTitles(project, file)
		if err != nil {
			return "", err
		}
		if len(titles) > 0 {
			fmt.Fprintf(&rules, "  # %s\n", file)
		}
		for _, t := range titles {
			number++
			fmt.Fprintf(&rules, "  %s-%d: %q # line %d\n", prefix, number, t.text, t.line)
		}
	}

	refs := map[string][]string{}
	for _, file := range code {
		source, err := readSource(project, file)
		if err != nil {
			return "", err
		}
		for _, s := range source.symbols {
			if s.Name == s.Own && used[s.Own] && typeName(s.Own) {
				ref := file + "#" + s.Name
				if term := splitName(s.Own); !slices.Contains(refs[term], ref) {
					refs[term] = append(refs[term], ref)
				}
			}
		}
	}

	var out strings.Builder
	fmt.Fprintf(&out, "# A draft from the tests under %s. Nothing in it is checked.\n", dir)
	out.WriteString("# Keep what is true, write each `is`, and put the ID of each rule that you keep into the name of its test.\n")
	out.WriteString("is: \"\"\n")
	if len(refs) > 0 {
		out.WriteString("terms:\n")
	}
	for _, term := range sortedKeys(refs) {
		fmt.Fprintf(&out, "  %s:\n    is: \"\"\n    code: [%s]\n", term, quoted(refs[term]))
	}
	if number > 0 {
		out.WriteString("rules:\n" + rules.String())
	}

	return out.String(), nil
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
	r.titles(tree.RootNode(), "", &titles)

	return titles, nil
}

func (r *reader) titles(n *sitter.Node, group string, into *[]title) {
	for _, child := range n.Children() {
		if !child.IsNamed() {
			continue
		}
		inside := group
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
			if group != "" {
				words = group + ": " + words
			}
			if !strings.HasPrefix(name, "describe") {
				*into = append(*into, title{words, line(first.StartPoint())})
				continue
			}
			inside = words
		case "function_declaration", "function_definition":
			name := r.field(child, "name")
			words := r.textOf(name)
			if after, ok := strings.CutPrefix(words, "Test"); ok && path.Ext(r.file) == ".go" {
				*into = append(*into, title{splitName(after), line(name.StartPoint())})
			} else if after, ok := strings.CutPrefix(words, "test_"); ok && path.Ext(r.file) == ".py" {
				*into = append(*into, title{splitName(after), line(name.StartPoint())})
			}
			continue
		}
		r.titles(child, inside, into)
	}
}
