package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/goccy/go-yaml"
)

// Norm is the whole model of one project: what exists and what must hold.
type Norm struct {
	// Docs and Tests are globs from the project root.
	Docs  []string `yaml:"docs"`
	Tests []string `yaml:"tests"`
	// Index lists the SCIP indexes of the code, as paths from the folder of the norm file.
	Index      []string             `yaml:"index"`
	Except     []Exception          `yaml:"except"`
	Terms      map[string]Term      `yaml:"terms"`
	Lifecycles map[string]Lifecycle `yaml:"lifecycles"`
	Invariants map[string]Invariant `yaml:"invariants"`
}

// Exception allows a banned word in some files, inside a phrase with another meaning, or both.
type Exception struct {
	Word    string `yaml:"word"`
	In      string `yaml:"in"`
	Phrase  string `yaml:"phrase"`
	Because string `yaml:"because"`
}

type Term struct {
	Is     string   `yaml:"is"`
	Banned []string `yaml:"banned"`
	// Code names the symbols that implement the term, as "path/to/file.ts#Name" or "file.go#Type.Method".
	Code  []string        `yaml:"code"`
	Links map[string]Link `yaml:"links"`
}

type Link struct {
	To    string `yaml:"to"`
	Count string `yaml:"count"`
}

// Invariant says what a rule is about. Its text lives in a document, as a "- ID. text" line.
type Invariant struct {
	About []string `yaml:"about"`
	// Untested is the reason why no test names this invariant.
	Untested string `yaml:"untested"`
}

// Load reads a norm file. An unknown or repeated key is an error, so a typo cannot hide a rule.
func Load(path string) (Norm, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Norm{}, err
	}

	var norm Norm
	if err := yaml.UnmarshalWithOptions(data, &norm, yaml.Strict()); err != nil {
		return Norm{}, fmt.Errorf("%s: %w", path, err)
	}

	if len(norm.Terms) == 0 {
		return Norm{}, fmt.Errorf("%s: no terms", path)
	}

	return norm, nil
}

// Find looks a term up without regard to case. A banned word is an error that names the right term.
func (norm Norm) Find(name string) (string, error) {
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

	return "", fmt.Errorf("unknown term %q", name)
}
