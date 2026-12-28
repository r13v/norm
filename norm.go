package main

import (
	"errors"
	"fmt"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"
)

// errNoTerms is the problem of a norm that has only its settings.
var errNoTerms = errors.New("no terms")

// Norm is the whole model of one project: what exists and what must hold.
type Norm struct {
	// Include lists globs of topics, from the folder of the norm file.
	Include []string `yaml:"include"`
	// Docs are globs from the project root.
	Docs  []string `yaml:"docs"`
	Tests []Suite  `yaml:"tests"`
	// Models are globs of TLA+ modules from the project root. Each has a .cfg beside it.
	Models []string `yaml:"models"`
	// Code are globs of the Go, Python and TypeScript files, from the project root.
	Code   []string        `yaml:"code"`
	Except []Exception     `yaml:"except"`
	Terms  map[string]Term `yaml:"terms"`
	Rules  map[string]Rule `yaml:"rules"`
	// Topics are the files that hold the terms and rules, in the order of their names.
	Topics []Topic `yaml:"-"`
}

// Topic is one file of the norm: a part of the project, named after the file.
type Topic struct {
	Name string `yaml:"-"`
	// Is is empty only for the main file.
	Is    string          `yaml:"is"`
	Terms map[string]Term `yaml:"terms"`
	Rules map[string]Rule `yaml:"rules"`
	// File is the path from the project root.
	File string `yaml:"-"`
}

// Suite is a set of test files that name rules in the same way.
type Suite struct {
	// Files is a glob from the project root.
	Files string `yaml:"files"`
	// Mark is a regular expression of the place where a test names its rules. An ID elsewhere, such
	// as in a comment, links nothing. Without a mark, an ID anywhere in the file counts.
	Mark string `yaml:"mark"`
}

// Exception allows a banned word in some files, inside a phrase with another meaning, or both.
type Exception struct {
	Word    string `yaml:"word"`
	In      string `yaml:"in"`
	Phrase  string `yaml:"phrase"`
	Because string `yaml:"because"`
}

type Term struct {
	Is string `yaml:"is"`
	// Banned words are wrong everywhere. Avoid words are wrong for this term only, so no text is
	// checked for them.
	Banned []string `yaml:"banned"`
	Avoid  []string `yaml:"avoid"`
	// Code names the symbols that implement the term, as "path/to/file.ts#Name" or "file.go#Type.Method".
	Code  []string        `yaml:"code"`
	Links map[string]Link `yaml:"links"`
	// Lifecycle is nil when the term has no states worth checking.
	Lifecycle *Lifecycle `yaml:"lifecycle"`
	// Place is the file and line of the entry, from the project root.
	Place string `yaml:"-"`
}

type Link struct {
	To    string `yaml:"to"`
	Count string `yaml:"count"`
}

// Rule is one thing that must always hold. Documents and tests name it by its ID.
type Rule struct {
	Text string `yaml:"text"`
	// About names the terms that the text does not name itself.
	About []string `yaml:"about"`
	// Never is the state that breaks the rule: one term and a condition on its lifecycle.
	Never map[string]Condition `yaml:"never"`
	// Untested is the reason why no test names this rule.
	Untested string `yaml:"untested"`
	// Place is the file and line of the entry, from the project root.
	Place string `yaml:"-"`
}

// UnmarshalYAML also reads a rule that is only its text.
func (r *Rule) UnmarshalYAML(unmarshal func(any) error) error {
	if unmarshal(&r.Text) == nil {
		return nil
	}
	type full Rule

	return unmarshal((*full)(r))
}

// Load reads a norm file and the files that it includes. An unknown, repeated or blank key is an
// error, so a slip cannot hide a rule. The places in the norm are relative to root.
func Load(root, path string) (Norm, error) {
	var norm Norm
	if err := decode(path, &norm); err != nil {
		return Norm{}, err
	}

	file, err := locate(root, path, norm.Terms, norm.Rules)
	if err != nil {
		return Norm{}, err
	}

	dir := filepath.Dir(path)
	files, err := expand(os.DirFS(dir), "include", norm.Include)
	if err != nil {
		return Norm{}, fmt.Errorf("%s: %w: write the topic, or add the line after it", path, err)
	}
	topics, terms, rules := merged[Topic]{}, merged[Term]{}, merged[Rule]{}
	if err := errors.Join(terms.add(path, norm.Terms), rules.add(path, norm.Rules)); err != nil {
		return Norm{}, err
	}
	if len(norm.Terms)+len(norm.Rules) > 0 {
		norm.Topics = append(norm.Topics, Topic{Name: topicName(path), Terms: norm.Terms, Rules: norm.Rules, File: file})
		topics[strings.ToLower(topicName(path))] = entry[Topic]{file: path}
	}
	for _, file := range files {
		file = filepath.Join(dir, file)
		topic := Topic{Name: topicName(file)}
		if err := decode(file, &topic); err != nil {
			return Norm{}, err
		}
		if topic.Is == "" {
			return Norm{}, fmt.Errorf("%s: no `is`: say what the topic is", file)
		}
		if topic.File, err = locate(root, file, topic.Terms, topic.Rules); err != nil {
			return Norm{}, err
		}
		if err := errors.Join(
			topics.add(file, map[string]Topic{strings.ToLower(topic.Name): topic}),
			terms.add(file, topic.Terms),
			rules.add(file, topic.Rules),
		); err != nil {
			return Norm{}, err
		}
		norm.Topics = append(norm.Topics, topic)
	}
	norm.Terms, norm.Rules = terms.values(), rules.values()

	if len(norm.Terms) == 0 {
		return Norm{}, fmt.Errorf("%s: %w", path, errNoTerms)
	}
	for term := range norm.Terms {
		// The name of the main file is fixed, so there the term wins.
		if topic, taken := topics[strings.ToLower(term)]; taken && topic.file != path {
			return Norm{}, fmt.Errorf("%s: the topic has the name of the term %q: rename the file, for example to the plural, or rename the term", topic.file, term)
		}
	}

	return norm, nil
}

func decode(path string, into any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}

	var raw any
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if at := blank(raw); at != "" {
		return fmt.Errorf("%s: %s has no value", path, at)
	}
	if err := yaml.UnmarshalWithOptions(data, into, yaml.Strict()); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}

	return nil
}

// locate sets the places of the terms and rules of one file, and gives its path from root.
func locate(root, path string, terms map[string]Term, rules map[string]Rule) (string, error) {
	absolute, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	file, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if file, err = filepath.Rel(absolute, file); err != nil {
		return "", err
	}
	file = filepath.ToSlash(file)

	tree, err := parser.ParseFile(path, 0)
	if err != nil {
		return "", err
	}
	for _, doc := range tree.Docs {
		for section, entries := range children(doc.Body) {
			for key := range children(entries) {
				place := fmt.Sprintf("%s:%d", file, key.GetToken().Position.Line)
				name := key.GetToken().Value
				if term, ok := terms[name]; ok && section.GetToken().Value == "terms" {
					term.Place = place
					terms[name] = term
				}
				if rule, ok := rules[name]; ok && section.GetToken().Value == "rules" {
					rule.Place = place
					rules[name] = rule
				}
			}
		}
	}

	return file, nil
}

// children gives the keys and values of a mapping, and nothing for another node.
func children(node ast.Node) iter.Seq2[ast.MapKeyNode, ast.Node] {
	return func(yield func(ast.MapKeyNode, ast.Node) bool) {
		mapping, ok := node.(ast.MapNode)
		if !ok {
			return
		}
		for entries := mapping.MapRange(); entries.Next(); {
			if !yield(entries.Key(), entries.Value()) {
				return
			}
		}
	}
}

func topicName(path string) string {
	return strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
}

// topic looks a topic up without regard to case.
func (norm Norm) topic(name string) (Topic, bool) {
	at := slices.IndexFunc(norm.Topics, func(t Topic) bool { return strings.EqualFold(t.Name, name) })
	if at < 0 {
		return Topic{}, false
	}

	return norm.Topics[at], true
}

// merged collects the entries of several files and remembers the file of each.
type merged[V any] map[string]entry[V]

type entry[V any] struct {
	value V
	file  string
}

func (m merged[V]) add(file string, entries map[string]V) error {
	for _, key := range sortedKeys(entries) {
		if other, taken := m[key]; taken {
			return fmt.Errorf("%s: %q is already in %s", file, key, other.file)
		}
		m[key] = entry[V]{entries[key], file}
	}

	return nil
}

func (m merged[V]) values() map[string]V {
	values := map[string]V{}
	for key, entry := range m {
		values[key] = entry.value
	}

	return values
}

// errBanned is about a word that a term bans.
var errBanned = errors.New("is banned")

// Find looks a term up without regard to case. The error for another word names the likely terms.
func (norm Norm) Find(name string) (string, error) {
	var likely []string
	for _, term := range sortedKeys(norm.Terms) {
		t := norm.Terms[term]
		if strings.Contains(strings.ToLower(term), strings.ToLower(name)) || edits(term, name) <= 2 ||
			slices.ContainsFunc(t.Avoid, func(word string) bool { return strings.EqualFold(word, name) }) {
			likely = append(likely, term)
		}
	}
	for term, t := range norm.Terms {
		if strings.EqualFold(term, name) {
			return term, nil
		}

		for _, word := range t.Banned {
			if strings.EqualFold(word, name) {
				return "", fmt.Errorf("%q %w, use %q", name, errBanned, term)
			}
		}
	}

	if len(likely) > 0 {
		return "", fmt.Errorf("unknown term %q, perhaps %s", name, strings.Join(likely, ", "))
	}

	return "", fmt.Errorf("unknown term %q", name)
}

// edits counts the letters to add, remove or replace to turn a into b, without regard to case.
func edits(a, b string) int {
	from, to := []rune(strings.ToLower(a)), []rune(strings.ToLower(b))
	row := make([]int, len(to)+1)
	for j := range row {
		row[j] = j
	}
	for i, r := range from {
		diagonal := row[0]
		row[0] = i + 1
		for j, s := range to {
			replace := diagonal
			if r != s {
				replace++
			}
			diagonal = row[j+1]
			row[j+1] = min(replace, row[j]+1, row[j+1]+1)
		}
	}

	return row[len(to)]
}

// blank returns the path of the first key without a value.
func blank(value any) string {
	switch value := value.(type) {
	case map[string]any:
		for _, key := range sortedKeys(value) {
			if value[key] == nil {
				return key
			}
			if at := blank(value[key]); at != "" {
				return key + " → " + at
			}
		}
	case []any:
		for i, item := range value {
			if item == nil {
				return fmt.Sprintf("item %d", i+1)
			}
			if at := blank(item); at != "" {
				return fmt.Sprintf("item %d → %s", i+1, at)
			}
		}
	}

	return ""
}
