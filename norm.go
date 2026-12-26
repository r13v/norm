package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/goccy/go-yaml"
)

// Norm is the whole model of one project: what exists and what must hold.
type Norm struct {
	// Include lists globs of more files with terms and rules, from the folder of the norm file.
	Include []string `yaml:"include"`
	// Docs are globs from the project root.
	Docs  []string `yaml:"docs"`
	Tests []Suite  `yaml:"tests"`
	// Index lists the SCIP indexes of the code, as paths from the folder of the norm file.
	Index  []string        `yaml:"index"`
	Except []Exception     `yaml:"except"`
	Terms  map[string]Term `yaml:"terms"`
	Rules  map[string]Rule `yaml:"rules"`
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
}

// Load reads a norm file and the files that it includes. An unknown, repeated or blank key is an
// error, so a slip cannot hide a rule.
func Load(path string) (Norm, error) {
	var norm Norm
	if err := decode(path, &norm); err != nil {
		return Norm{}, err
	}

	dir := filepath.Dir(path)
	files, err := expand(os.DirFS(dir), "include", norm.Include)
	if err != nil {
		return Norm{}, fmt.Errorf("%s: %w", path, err)
	}
	terms, rules := merged[Term]{}, merged[Rule]{}
	if err := errors.Join(terms.add(path, norm.Terms), rules.add(path, norm.Rules)); err != nil {
		return Norm{}, err
	}
	for _, file := range files {
		file = filepath.Join(dir, file)
		var part struct {
			Terms map[string]Term `yaml:"terms"`
			Rules map[string]Rule `yaml:"rules"`
		}
		if err := decode(file, &part); err != nil {
			return Norm{}, err
		}
		if err := errors.Join(terms.add(file, part.Terms), rules.add(file, part.Rules)); err != nil {
			return Norm{}, err
		}
	}
	norm.Terms, norm.Rules = terms.values(), rules.values()

	if len(norm.Terms) == 0 {
		return Norm{}, fmt.Errorf("%s: no terms", path)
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

// merged collects the entries of several files and remembers the file of each.
type merged[V any] map[string]struct {
	value V
	file  string
}

func (m merged[V]) add(file string, entries map[string]V) error {
	for _, key := range sortedKeys(entries) {
		if other, taken := m[key]; taken {
			return fmt.Errorf("%s: %q is already in %s", file, key, other.file)
		}
		m[key] = struct {
			value V
			file  string
		}{entries[key], file}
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
				return "", fmt.Errorf("%q is banned, use %q", name, term)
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
