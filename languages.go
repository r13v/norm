package main

import (
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"

	sitter "github.com/odvcencio/gotreesitter"
	golang "github.com/odvcencio/gotreesitter/grammars/go"
	"github.com/odvcencio/gotreesitter/grammars/python"
	"github.com/odvcencio/gotreesitter/grammars/tsx"
	"github.com/odvcencio/gotreesitter/grammars/typescript"
)

// language says how a grammar writes definitions. The words are the node types of tree-sitter.
type language struct {
	grammar func() *sitter.Language
	// names gives the field that holds the name of a definition, by the type of its node.
	names map[string]string
	// closed nodes hold only what no other file can see, such as the body of a function.
	closed map[string]bool
	// wrappers stand between a definition and its comment, such as `export`.
	wrappers map[string]bool
	imports  func(*reader, *sitter.Node) bool
}

var languages = map[string]*language{
	".go":  &goLanguage,
	".py":  &pythonLanguage,
	".ts":  typescriptLanguage(typescript.Language),
	".mts": typescriptLanguage(typescript.Language),
	".tsx": typescriptLanguage(tsx.Language),
}

var goLanguage = language{
	grammar: sync.OnceValue(golang.Language),
	names: map[string]string{
		"function_declaration": "name", "method_declaration": "name", "type_spec": "name", "type_alias": "name",
		"field_declaration": "name", "method_elem": "name", "const_spec": "name", "var_spec": "name",
	},
	closed:   set("block", "func_literal", "literal_value", "parameter_list", "type_parameter_list"),
	wrappers: set("type_declaration", "const_declaration", "var_declaration", "var_spec_list"),
	imports:  (*reader).goImport,
}

var pythonLanguage = language{
	grammar: sync.OnceValue(python.Language),
	names: map[string]string{
		"class_definition": "name", "function_definition": "name", "assignment": "left",
		"type_alias_statement": "left",
	},
	closed:   set("lambda", "parameters", "argument_list"),
	wrappers: set("decorated_definition", "expression_statement"),
	imports:  (*reader).pythonImport,
}

func typescriptLanguage(grammar func() *sitter.Language) *language {
	return &language{
		grammar: sync.OnceValue(grammar),
		names: map[string]string{
			"class_declaration": "name", "abstract_class_declaration": "name", "interface_declaration": "name",
			"type_alias_declaration": "name", "enum_declaration": "name", "enum_assignment": "name",
			"function_declaration": "name", "generator_function_declaration": "name", "function_signature": "name",
			"internal_module": "name", "module": "name", "variable_declarator": "name",
			"public_field_definition": "name", "method_definition": "name", "method_signature": "name",
			"abstract_method_signature": "name", "property_signature": "name", "pair": "key",
		},
		closed: set("arrow_function", "function_expression", "generator_function", "class_static_block",
			"formal_parameters", "type_parameters", "jsx_element", "jsx_self_closing_element"),
		wrappers: set("export_statement", "ambient_declaration", "lexical_declaration", "variable_declaration", "expression_statement"),
		imports:  (*reader).typescriptImport,
	}
}

func set(words ...string) map[string]bool {
	m := map[string]bool{}
	for _, word := range words {
		m[word] = true
	}

	return m
}

// source is what one file gives to the index.
type source struct {
	symbols []Symbol
	imports []imported
	// names counts the names that the file uses, and the members of them, as "module.Name".
	names map[string]int
	// defaultName is the definition that TypeScript exports as the default.
	defaultName string
	// pkg is the name of the Go package.
	pkg string
}

// imported is one name that a file takes from another.
type imported struct {
	module string
	// name is empty for a whole module. local is what this file calls it.
	name, local string
	// again marks an export of the name from the other file, which this file itself cannot use.
	again bool
	// files are what the module is in the project, none for a library.
	files []string
}

// everyName is the name in `from shop import *`.
const everyName = "*"

// reader collects a source from the syntax tree of a file.
type reader struct {
	*source
	file     string
	text     []byte
	grammar  *sitter.Language
	language *language
}

func readSource(project fs.FS, file string) (*source, error) {
	text, err := fs.ReadFile(project, file)
	if err != nil {
		return nil, err
	}
	l := languages[path.Ext(file)]
	r := &reader{source: &source{names: map[string]int{}}, file: file, text: text, grammar: l.grammar(), language: l}
	tree, err := sitter.NewParser(r.grammar).Parse(text)
	if err != nil {
		return nil, err
	}
	defer tree.Release()

	r.define(tree.RootNode(), "")
	r.use(tree.RootNode())

	return r.source, nil
}

func (r *reader) kind(n *sitter.Node) string { return n.Type(r.grammar) }

func (r *reader) field(n *sitter.Node, name string) *sitter.Node {
	return n.ChildByFieldName(name, r.grammar)
}

// textOf is empty for a node that is not there.
func (r *reader) textOf(n *sitter.Node) string {
	if n == nil {
		return ""
	}

	return n.Text(r.text)
}

// define adds the definitions inside a node, whose names start with the owner.
func (r *reader) define(n *sitter.Node, owner string) {
	for _, child := range n.Children() {
		kind := r.kind(child)
		if kind == "formal_parameters" {
			r.parameterProperties(child, owner)
		}
		if !child.IsNamed() || r.language.closed[kind] {
			continue
		}
		inside := owner
		for _, name := range r.namesOf(child, kind) {
			full := r.textOf(name)
			if kind == "method_declaration" {
				full = r.receiver(child) + "." + full
			}
			if owner != "" {
				full = owner + "." + full
			}
			r.add(child, name, full)
			// `a = b = 1` holds one assignment in the other, but b is no member of a.
			if kind != "assignment" {
				inside = full
			}
		}
		switch kind {
		case "statement_block":
			// Only the block of a namespace is open to other files.
			if parent := r.kind(n); parent != "internal_module" && parent != "module" {
				continue
			}
		case "function_definition":
			r.attributes(child, owner)
			continue
		case "export_statement":
			r.exportDefault(child)
		}
		r.define(child, inside)
	}
}

// namesOf gives the names that a node defines: none, one, or several as in `a, b = 1, 2`.
func (r *reader) namesOf(n *sitter.Node, kind string) []*sitter.Node {
	field, defines := r.language.names[kind]
	if !defines {
		if kind == "property_identifier" && r.kind(n.Parent()) == "enum_body" {
			return []*sitter.Node{n}
		}

		return nil
	}

	var names []*sitter.Node
	for i, child := range n.Children() {
		if n.FieldNameForChild(i, r.grammar) == field {
			names = append(names, r.identifiers(child)...)
		}
	}
	if embedded := r.field(n, "type"); kind == "field_declaration" && len(names) == 0 && embedded != nil {
		return r.embeddedName(embedded)
	}

	return names
}

// embeddedName is the last part of the type that a Go struct embeds: Mutex for *sync.Mutex.
func (r *reader) embeddedName(n *sitter.Node) []*sitter.Node {
	switch r.kind(n) {
	case "type_identifier":
		return []*sitter.Node{n}
	case "qualified_type":
		return []*sitter.Node{r.field(n, "name")}
	case "generic_type":
		return r.embeddedName(r.field(n, "type"))
	}

	return nil
}

// parameterProperties adds the members that a TypeScript constructor declares as its parameters.
func (r *reader) parameterProperties(parameters *sitter.Node, method string) {
	class, isMember := strings.CutSuffix(method, ".constructor")
	if !isMember {
		return
	}
	for _, parameter := range parameters.Children() {
		for _, child := range parameter.Children() {
			if kind := r.kind(child); kind == "accessibility_modifier" || kind == "readonly" {
				name := r.field(parameter, "pattern")
				r.add(parameter, name, class+"."+r.textOf(name))
				break
			}
		}
	}
}

// identifiers finds the names in a name node or in a pattern. A computed name has none.
func (r *reader) identifiers(n *sitter.Node) []*sitter.Node {
	switch r.kind(n) {
	case "pair_pattern":
		return r.identifiers(r.field(n, "value"))
	case "assignment_pattern", "object_assignment_pattern":
		return r.identifiers(r.field(n, "left"))
	case "string", "pattern_list", "tuple_pattern", "list_pattern", "list_splat_pattern", "type",
		"array_pattern", "object_pattern", "rest_pattern":
	case "identifier", "type_identifier", "field_identifier", "property_identifier", "private_property_identifier",
		"shorthand_property_identifier_pattern", "string_fragment", "string_content":
		return []*sitter.Node{n}
	default:
		return nil
	}

	var names []*sitter.Node
	for _, child := range n.Children() {
		if child.IsNamed() {
			names = append(names, r.identifiers(child)...)
		}
	}

	return names
}

// receiver is the type of a Go method.
func (r *reader) receiver(method *sitter.Node) string {
	name := strings.TrimLeft(r.textOf(r.field(method, "receiver")), "(")
	name, _, _ = strings.Cut(strings.TrimRight(name, ") "), "[")
	if at := strings.LastIndexAny(name, " *"); at >= 0 {
		name = name[at+1:]
	}

	return name
}

// attributes adds what the methods of a Python class set on self.
func (r *reader) attributes(function *sitter.Node, class string) {
	if class == "" {
		return
	}
	var walk func(n *sitter.Node)
	walk = func(n *sitter.Node) {
		if left := r.field(n, "left"); left != nil && r.kind(n) == "assignment" {
			targets := []*sitter.Node{left}
			if r.kind(left) == "pattern_list" {
				targets = left.Children()
			}
			for _, target := range targets {
				if r.kind(target) != "attribute" || r.textOf(r.field(target, "object")) != "self" {
					continue
				}
				name := r.field(target, "attribute")
				full := class + "." + r.textOf(name)
				if !slices.ContainsFunc(r.symbols, func(s Symbol) bool { return s.Name == full }) {
					r.add(n, name, full)
				}
			}
		}
		for _, child := range n.Children() {
			if child.IsNamed() {
				walk(child)
			}
		}
	}
	walk(function)
}

func (r *reader) exportDefault(n *sitter.Node) {
	isDefault := false
	for _, child := range n.Children() {
		isDefault = isDefault || r.kind(child) == "default"
	}
	if !isDefault {
		return
	}
	if value := r.field(n, "value"); value != nil {
		r.defaultName = r.textOf(value)
	} else if declaration := r.field(n, "declaration"); declaration != nil {
		r.defaultName = r.textOf(r.field(declaration, "name"))
	}
}

func (r *reader) add(n, name *sitter.Node, full string) {
	r.symbols = append(r.symbols, Symbol{
		File: r.file, Line: line(name.StartPoint()), Name: full, Own: r.textOf(name), Comments: r.commentsOf(n),
	})
}

func line(p sitter.Point) int { return int(p.Row) + 1 }

var commentMark = regexp.MustCompile(`(?m)^[ \t]*(?://+|/\*+|\*+/|\*+|#+)|\*+/$`)

func bareComment(text string) string {
	return strings.TrimSpace(commentMark.ReplaceAllString(text, ""))
}

// commentsOf finds the comments right above a definition and above its group, and its docstring.
func (r *reader) commentsOf(n *sitter.Node) []Comment {
	var comments []Comment
	if docstring := r.docstring(n); docstring != nil {
		comments = append(comments, r.comment([]*sitter.Node{docstring}))
	}

	for {
		var above []*sitter.Node
		below := n
		for c := n.PrevSibling(); c != nil && r.kind(c) == "comment" && c.EndPoint().Row+1 >= below.StartPoint().Row; c = c.PrevSibling() {
			// A comment at the end of a line of code belongs to that line.
			if before := c.PrevSibling(); before != nil && r.kind(before) != "comment" && before.EndPoint().Row == c.StartPoint().Row {
				break
			}
			above = append([]*sitter.Node{c}, above...)
			below = c
		}
		if len(above) > 0 {
			comments = append(comments, r.comment(above))
		}

		parent := n.Parent()
		if parent == nil || !r.language.wrappers[r.kind(parent)] {
			return comments
		}
		for i := range parent.NamedChildCount() {
			if first := parent.NamedChild(i); r.kind(first) != "comment" && r.kind(first) != "decorator" {
				if first.StartByte() != n.StartByte() {
					return comments
				}
				break
			}
		}
		n = parent
	}
}

func (r *reader) comment(nodes []*sitter.Node) Comment {
	var text []string
	for _, c := range nodes {
		text = append(text, bareComment(r.textOf(c)))
	}

	return Comment{strings.Join(text, "\n"), line(nodes[0].StartPoint()), line(nodes[len(nodes)-1].EndPoint())}
}

func (r *reader) docstring(n *sitter.Node) *sitter.Node {
	if kind := r.kind(n); kind != "class_definition" && kind != "function_definition" {
		return nil
	}
	first := r.field(n, "body").NamedChild(0)
	if first != nil && r.kind(first) == "expression_statement" {
		first = first.NamedChild(0)
	}
	if first == nil || r.kind(first) != "string" {
		return nil
	}

	return first
}

// use counts the names that a node uses and collects its imports.
func (r *reader) use(n *sitter.Node) {
	if r.language.imports(r, n) {
		return
	}
	switch r.kind(n) {
	case "identifier", "type_identifier", "shorthand_property_identifier", "package_identifier":
		r.names[r.textOf(n)]++
	case "member_expression", "nested_type_identifier", "nested_identifier", "selector_expression", "qualified_type", "attribute":
		// Only a chain of names can lead to another file.
		if text := r.textOf(n); chain.MatchString(text) {
			r.names[text]++
		}
		// The rest is the name of a member.
		r.use(n.NamedChild(0))
		return
	case "comment":
		return
	}
	for _, child := range n.Children() {
		if child.IsNamed() {
			r.use(child)
		}
	}
}

var chain = regexp.MustCompile(`^[\pL_$][\pL\pN_$]*(?:\.[\pL_$][\pL\pN_$]*)+$`)

func (r *reader) goImport(n *sitter.Node) bool {
	switch r.kind(n) {
	case "package_clause":
		r.pkg = r.textOf(n.NamedChild(0))
		return true
	case "import_spec":
		module := strings.Trim(r.textOf(r.field(n, "path")), "\"`")
		m := imported{module: module, local: r.textOf(r.field(n, "name"))}
		if m.local == "." {
			m.name = everyName
		}
		r.imports = append(r.imports, m)
		return true
	}

	return false
}

func (r *reader) pythonImport(n *sitter.Node) bool {
	kind := r.kind(n)
	if kind != "import_statement" && kind != "import_from_statement" {
		return false
	}
	module := r.textOf(r.field(n, "module_name"))
	for i, child := range n.Children() {
		if r.kind(child) == "wildcard_import" {
			r.imports = append(r.imports, imported{module: module, name: everyName})
		}
		if n.FieldNameForChild(i, r.grammar) != "name" {
			continue
		}
		name, local := r.textOf(child), r.textOf(child)
		if r.kind(child) == "aliased_import" {
			name, local = r.textOf(r.field(child, "name")), r.textOf(r.field(child, "alias"))
		}
		if kind == "import_statement" {
			r.imports = append(r.imports, imported{module: name, local: local})
			continue
		}
		// The name can be a module of the package.
		r.imports = append(r.imports,
			imported{module: module, name: name, local: local},
			imported{module: strings.TrimSuffix(module, ".") + "." + name, local: local})
	}

	return true
}

func (r *reader) typescriptImport(n *sitter.Node) bool {
	if called := r.field(n, "function"); called != nil && r.kind(called) == "import" {
		if module := r.field(n, "arguments").NamedChild(0); module != nil && r.kind(module) == "string" {
			r.imports = append(r.imports, imported{module: strings.Trim(r.textOf(module), "\"'")})
		}
		return true
	}

	from := r.field(n, "source")
	kind := r.kind(n)
	again := kind == "export_statement"
	if !again && kind != "import_statement" || from == nil && (!again || r.field(n, "declaration") != nil || r.field(n, "value") != nil) {
		return false
	}
	module := strings.Trim(r.textOf(from), "\"'`")
	if from == nil {
		// `export { a as b }` gives a name of this file another one.
		module = "./" + path.Base(r.file)
	}
	found := len(r.imports)
	var walk func(n *sitter.Node)
	walk = func(n *sitter.Node) {
		for _, child := range n.Children() {
			switch r.kind(child) {
			case "import_specifier", "export_specifier":
				name := r.textOf(r.field(child, "name"))
				local := r.textOf(r.field(child, "alias"))
				if local == "" {
					local = name
				}
				r.imports = append(r.imports, imported{module: module, name: name, local: local, again: again})
			case "namespace_import", "namespace_export":
				r.imports = append(r.imports, imported{module: module, local: r.textOf(child.NamedChild(0)), again: again})
			case "identifier":
				r.imports = append(r.imports, imported{module: module, name: "default", local: r.textOf(child)})
			case "import_clause", "named_imports", "export_clause":
				walk(child)
			}
		}
	}
	walk(n)
	if len(r.imports) == found {
		m := imported{module: module, again: again}
		if again {
			m.name = everyName
		}
		r.imports = append(r.imports, m)
	}

	return true
}
