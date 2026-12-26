package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"path"
	"strings"

	"github.com/tailscale/hujson"
)

// resolve finds the files of the project that the imports of a file mean.
func (x *Index) resolve(file string) error {
	s := x.files[file]
	for i := range s.imports {
		m := &s.imports[i]
		var err error
		switch path.Ext(file) {
		case ".go":
			err = x.resolveGo(file, m)
		case ".py":
			m.files = x.resolvePython(file, m.module)
		default:
			err = x.resolveTypeScript(file, m)
		}
		if err != nil {
			return err
		}
		for _, f := range m.files {
			x.importers[f] = append(x.importers[f], importer{file, *m})
		}
	}

	return nil
}

func (x *Index) resolveGo(file string, m *imported) error {
	mod, err := x.above(path.Dir(file), "go.mod")
	if err != nil || mod.file == "" {
		return err
	}
	dir, inside := strings.CutPrefix(m.module+"/", mod.module+"/")
	if !inside {
		return nil
	}
	dir = path.Join(path.Dir(mod.file), dir)
	for _, other := range x.goFiles[dir] {
		// The external test of a package sees what the inner tests export.
		if !isGoTest(other) || path.Dir(file) == dir && x.files[other].pkg != x.files[file].pkg {
			m.files = append(m.files, other)
			if m.local == "" {
				m.local = x.files[other].pkg
			}
		}
	}

	return nil
}

// resolvePython looks for an absolute module from the folder of the file upwards, because the
// project does not say where its packages start.
func (x *Index) resolvePython(file, module string) []string {
	name := strings.TrimLeft(module, ".")
	dots := len(module) - len(name)
	inner := strings.ReplaceAll(name, ".", "/")
	dir := path.Dir(file)
	for range dots - 1 {
		dir = path.Dir(dir)
	}
	for {
		for _, start := range []string{dir, path.Join(dir, "src")} {
			for _, candidate := range []string{path.Join(start, inner) + ".py", path.Join(start, inner, "__init__.py")} {
				if x.files[candidate] != nil {
					return []string{candidate}
				}
			}
		}
		if dots > 0 || dir == "." {
			return nil
		}
		dir = path.Dir(dir)
	}
}

func (x *Index) resolveTypeScript(file string, m *imported) error {
	if strings.HasPrefix(m.module, ".") {
		m.files = x.typescriptFile(path.Join(path.Dir(file), m.module))
		return nil
	}

	config, err := x.above(path.Dir(file), "tsconfig.json")
	if err != nil {
		return err
	}
	// Of the patterns that fit, TypeScript takes the most exact one.
	best, rest, exactness := "", "", -1
	for pattern := range config.paths {
		before, after, wild := strings.Cut(pattern, "*")
		middle, fits := strings.CutPrefix(m.module, before)
		middle, ends := strings.CutSuffix(middle, after)
		exact := len(before)
		if !wild {
			fits, exact = m.module == pattern, math.MaxInt
		}
		if fits && ends && exact > exactness {
			best, rest, exactness = pattern, middle, exact
		}
	}
	for _, target := range config.paths[best] {
		if m.files = x.typescriptFile(strings.Replace(target, "*", rest, 1)); len(m.files) > 0 {
			return nil
		}
	}
	if best == "" && config.base != "" {
		m.files = x.typescriptFile(path.Join(config.base, m.module))
	}

	return nil
}

func (x *Index) typescriptFile(name string) []string {
	bare := name
	for _, ext := range []string{".js", ".jsx", ".mjs"} {
		bare = strings.TrimSuffix(bare, ext)
	}
	for _, candidate := range []string{name, bare + ".ts", bare + ".tsx", bare + ".mts", path.Join(name, "index.ts"), path.Join(name, "index.tsx")} {
		if x.files[candidate] != nil {
			return []string{candidate}
		}
	}

	return nil
}

// settings is what a go.mod or a tsconfig.json says about imports, with paths from the project root.
type settings struct {
	file string
	// module is the name of the Go module.
	module string
	// base is where TypeScript looks for a module without dots, and paths are its patterns.
	base  string
	paths map[string][]string
}

// above reads the nearest file of this name in the folder and those above it.
func (x *Index) above(dir, name string) (settings, error) {
	file := path.Join(dir, name)
	if known, ok := x.settings[file]; ok {
		return known, nil
	}

	var found settings
	data, err := fs.ReadFile(x.project, file)
	switch {
	case errors.Is(err, fs.ErrNotExist) && dir != ".":
		found, err = x.above(path.Dir(dir), name)
	case errors.Is(err, fs.ErrNotExist):
		err = nil
	case err == nil:
		if name == "go.mod" {
			found.module = moduleName(string(data))
		} else {
			found, err = readTSConfig(x.project, file)
		}
		found.file = file
	}
	if err != nil {
		return settings{}, err
	}
	x.settings[file] = found

	return found, nil
}

func moduleName(mod string) string {
	for line := range strings.Lines(mod) {
		if fields := strings.Fields(line); len(fields) > 1 && fields[0] == "module" {
			return strings.Trim(fields[1], "\"")
		}
	}

	return ""
}

func readTSConfig(project fs.FS, file string) (settings, error) {
	data, err := fs.ReadFile(project, file)
	if err != nil {
		return settings{}, err
	}
	plain, err := hujson.Standardize(data)
	if err != nil {
		return settings{}, fmt.Errorf("%s: %w", file, err)
	}
	var config struct {
		Extends         any `json:"extends"`
		CompilerOptions struct {
			BaseURL string              `json:"baseUrl"`
			Paths   map[string][]string `json:"paths"`
		} `json:"compilerOptions"`
	}
	if err := json.Unmarshal(plain, &config); err != nil {
		return settings{}, fmt.Errorf("%s: %w", file, err)
	}

	var found settings
	parents, many := config.Extends.([]any)
	if !many {
		parents = []any{config.Extends}
	}
	for _, parent := range parents {
		// A config of a library knows nothing about the folders of this project.
		name, _ := parent.(string)
		if !strings.HasPrefix(name, ".") {
			continue
		}
		if path.Ext(name) != ".json" {
			name += ".json"
		}
		from, err := readTSConfig(project, path.Join(path.Dir(file), name))
		if err != nil {
			return settings{}, fmt.Errorf("%s: extends: %w", file, err)
		}
		found.base = cmp.Or(from.base, found.base)
		if from.paths != nil {
			found.paths = from.paths
		}
	}

	if config.CompilerOptions.BaseURL != "" {
		found.base = path.Join(path.Dir(file), config.CompilerOptions.BaseURL)
	}
	if config.CompilerOptions.Paths != nil {
		found.paths = map[string][]string{}
		for pattern, targets := range config.CompilerOptions.Paths {
			for _, target := range targets {
				found.paths[pattern] = append(found.paths[pattern], path.Join(cmp.Or(found.base, path.Dir(file)), target))
			}
		}
	}

	return found, nil
}
