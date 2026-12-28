package main

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"runtime"
	"slices"
	"strings"
	"sync"
)

// Index is what Norm knows about the code: its definitions and who imports them.
type Index struct {
	Symbols []Symbol
	project fs.FS
	files   map[string]*source
	// goFiles gives the Go files of a folder, and settings the parsed go.mod and tsconfig.json files.
	goFiles  map[string][]string
	settings map[string]settings
	// importers gives the imports of a file by the others.
	importers map[string][]importer
}

type importer struct {
	file string
	imported
}

// Symbol is one definition outside the body of a function.
type Symbol struct {
	File string
	Line int
	// Name is the full name inside the file, such as "Order.close"; Own is its last part.
	Name, Own string
	// Comments are the one above the name, the one above its group, and a docstring.
	Comments []Comment
}

type Comment struct {
	Text        string
	First, Last int
}

// BuildIndex reads the code of a norm, and its tests for what they use. It returns nil when the norm
// names no code.
func BuildIndex(norm Norm, project fs.FS) (*Index, error) {
	if len(norm.Code) == 0 {
		return nil, nil
	}
	files, err := expand(project, "code", norm.Code)
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		if languages[path.Ext(file)] == nil {
			return nil, fmt.Errorf("code: %s: Norm reads only %s", file, strings.Join(sortedKeys(languages), ", "))
		}
	}

	var others []string
	for _, suite := range norm.Tests {
		tests, err := expand(project, "tests", []string{suite.Files})
		if err != nil {
			return nil, err
		}
		for _, file := range tests {
			if languages[path.Ext(file)] != nil && !slices.Contains(files, file) && !slices.Contains(others, file) {
				others = append(others, file)
			}
		}
	}

	return indexOfFiles(project, files, others)
}

// indexOfFiles reads the code, and the other files only for what they use.
func indexOfFiles(project fs.FS, files, others []string) (*Index, error) {
	code := len(files)
	files = slices.Concat(files, others)

	sources := make([]*source, len(files))
	failures := make([]error, len(files))
	next := make(chan int)
	var workers sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		workers.Go(func() {
			for i := range next {
				sources[i], failures[i] = readSource(project, files[i])
			}
		})
	}
	for i := range files {
		next <- i
	}
	close(next)
	workers.Wait()
	if err := errors.Join(failures...); err != nil {
		return nil, err
	}

	index := &Index{project: project, files: map[string]*source{}, goFiles: map[string][]string{}, settings: map[string]settings{}, importers: map[string][]importer{}}
	for i, file := range files {
		index.files[file] = sources[i]
		if i < code {
			index.Symbols = append(index.Symbols, sources[i].symbols...)
		}
		if path.Ext(file) == ".go" {
			index.goFiles[path.Dir(file)] = append(index.goFiles[path.Dir(file)], file)
		}
	}
	for _, file := range files {
		if err := index.resolve(file); err != nil {
			return nil, err
		}
	}

	return index, nil
}

// Find returns the definitions of "path/to/file.ts#Name". One name can be a type and a value.
func (x *Index) Find(ref string) []Symbol {
	file, name, _ := strings.Cut(ref, "#")

	var found []Symbol
	for _, s := range x.Symbols {
		if name != "" && s.File == file && s.Name == name {
			found = append(found, s)
		}
	}

	return found
}

// UsedIn counts the uses of a top-level name in the other files. It follows imports, not types.
func (x *Index) UsedIn(file, name string) map[string]int {
	uses := x.uses([]place{{file, name}})
	delete(uses, file)

	return uses
}

// usedWithin is true when a file or a folder uses the definition "path/to/file.ts#Name" of another place.
func (x *Index) usedWithin(ref, where string) bool {
	file, name, _ := strings.Cut(ref, "#")
	if x.files[file] == nil || within(file, where) {
		return false
	}
	name, _, _ = strings.Cut(name, ".")
	for user := range x.uses([]place{{file, name}}) {
		if within(user, where) {
			return true
		}
	}

	return false
}

// UsersOf finds the files that use or import something of a file or of a folder.
func (x *Index) UsersOf(where string) map[string]bool {
	users := map[string]bool{}
	var places []place
	for file, s := range x.files {
		if !within(file, where) {
			continue
		}
		for _, d := range s.symbols {
			// A Go method can stand in another file than its type.
			name, _, _ := strings.Cut(d.Name, ".")
			places = append(places, place{file, name})
		}
		for _, i := range x.importers[file] {
			// A Go file imports a whole package, so there only the names count.
			if path.Ext(file) != ".go" {
				users[i.file] = true
			}
		}
	}
	for user := range x.uses(places) {
		users[user] = true
	}

	return users
}

// place is a file and a name that others can take from it.
type place struct{ file, name string }

// uses counts the uses of the names by file, also through the files that pass the names on.
func (x *Index) uses(places []place) map[string]int {
	uses := map[string]int{}
	seen := map[place]bool{}
	// whole keeps the names that a file has through an import of a whole module, as "shop.Order".
	whole := map[place]bool{}
	for len(places) > 0 {
		p := places[0]
		places = places[1:]
		if seen[p] {
			continue
		}
		seen[p] = true
		if x.files[p.file].defaultName == p.name {
			places = append(places, place{p.file, "default"})
		}

		for _, f := range x.goFiles[path.Dir(p.file)] {
			if x.seesWithoutImport(f, p.file) {
				uses[f] += x.files[f].names[p.name]
			}
		}
		for _, i := range x.importers[p.file] {
			local, ok := i.localName(p.name)
			// Modules that import each other whole would give "a.b.a.b.Order" without an end.
			if !ok || i.name == "" && whole[p] {
				continue
			}
			if !i.again {
				uses[i.file] += x.files[i.file].names[local]
			}
			if path.Ext(i.file) != ".go" {
				places = append(places, place{i.file, local})
				whole[place{i.file, local}] = i.name == "" || whole[p]
			}
		}
	}
	maps.DeleteFunc(uses, func(_ string, n int) bool { return n == 0 })

	return uses
}

// localName is what the importing file calls a name of the module: "Order", or "shop.Order" when it
// imports the whole module as shop.
func (m imported) localName(name string) (string, bool) {
	switch {
	case m.name == everyName:
		return name, true
	case m.name == "":
		return m.local + "." + name, m.local != ""
	case m.name == name:
		return m.local, true
	}
	member, ok := strings.CutPrefix(name, m.name+".")

	return m.local + "." + member, ok
}

// within says whether a file is the path or lies in it.
func within(file, path string) bool {
	return path == "." || file == path || strings.HasPrefix(file, path+"/")
}

// seesWithoutImport is true for two Go files of one package. Only a test sees what a test defines.
func (x *Index) seesWithoutImport(user, file string) bool {
	return user != file && path.Ext(user) == ".go" && path.Ext(file) == ".go" && path.Dir(user) == path.Dir(file) &&
		x.files[user].pkg == x.files[file].pkg && (isGoTest(user) || !isGoTest(file))
}

func isGoTest(file string) bool { return strings.HasSuffix(file, "_test.go") }
