package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/scip-code/scip/bindings/go/scip"
	"google.golang.org/protobuf/proto"
)

// Index is what Norm needs from the SCIP indexes of the code.
type Index struct {
	Symbols []Symbol
	files   []indexedFile
	// uses counts the references to a symbol by file.
	uses map[string]map[string]int
}

// Symbol is one definition that other files can see. SCIP calls the rest local.
type Symbol struct {
	id   string
	File string
	Line int
	// Name is the full name inside the file, such as "Order.close"; Own is its last part.
	Name, Own string
	Comment   string
}

type indexedFile struct {
	path, index string
	built       time.Time
}

// literalNumber ends the names that scip-typescript gives to the keys of object literals.
var literalNumber = regexp.MustCompile(`\d+$`)

// LoadIndex merges the indexes of a norm. It returns nil when the norm names none.
func LoadIndex(norm Norm, normPath string) (*Index, error) {
	if len(norm.Index) == 0 {
		return nil, nil
	}

	index := &Index{uses: map[string]map[string]int{}}
	for _, name := range norm.Index {
		path := filepath.Join(filepath.Dir(normPath), name)
		if err := index.add(path); err != nil {
			return nil, fmt.Errorf("index: %w", err)
		}
	}

	return index, nil
}

func (x *Index) add(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var raw scip.Index
	if err := proto.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if len(raw.Documents) == 0 {
		return fmt.Errorf("%s: no files in it", path)
	}

	commented := map[string]bool{}
	for _, doc := range raw.Documents {
		x.files = append(x.files, indexedFile{doc.RelativePath, path, info.ModTime()})

		lines := map[string]int{}
		for _, o := range doc.Occurrences {
			if scip.IsLocalSymbol(o.Symbol) {
				continue
			}
			if !scip.SymbolRole_Definition.Matches(o) {
				if x.uses[o.Symbol] == nil {
					x.uses[o.Symbol] = map[string]int{}
				}
				x.uses[o.Symbol][doc.RelativePath]++
				continue
			}
			if r, ok := o.SourceRange(); ok && lines[o.Symbol] == 0 {
				lines[o.Symbol] = int(r.Start.Line) + 1
			}
		}

		for _, info := range doc.Symbols {
			if scip.IsLocalSymbol(info.Symbol) {
				continue
			}
			s, err := newSymbol(info)
			if err != nil {
				return fmt.Errorf("%s: %w", path, err)
			}
			s.File, s.Line = doc.RelativePath, lines[info.Symbol]
			// A Go package repeats its comment in each of its files.
			if commented[s.id] {
				s.Comment = ""
			}
			commented[s.id] = commented[s.id] || s.Comment != ""
			x.Symbols = append(x.Symbols, s)
		}
	}

	return nil
}

func newSymbol(info *scip.SymbolInformation) (Symbol, error) {
	parsed, err := scip.ParseSymbol(info.Symbol)
	if err != nil {
		return Symbol{}, fmt.Errorf("symbol %q: %w", info.Symbol, err)
	}

	s := Symbol{id: info.Symbol}
	var names []string
	for _, d := range parsed.Descriptors {
		switch d.Suffix {
		case scip.Descriptor_Namespace:
			// The module or the package, not a name inside the file.
		case scip.Descriptor_Meta:
			names = append(names, literalNumber.ReplaceAllString(d.Name, ""))
		default:
			names = append(names, d.Name)
		}
	}
	// A destructured parameter is named by its whole pattern, line breaks included.
	s.Name = strings.Join(strings.Fields(strings.Join(names, ".")), " ")
	if len(names) > 0 {
		s.Own = names[len(names)-1]
	}

	var comment []string
	for _, text := range info.Documentation {
		// scip-typescript puts the signature before the comment.
		if !strings.HasPrefix(text, "```") {
			comment = append(comment, text)
		}
	}
	s.Comment = strings.Join(comment, "\n")

	return s, nil
}

// Fresh fails when a file changed after its index was built: the answers would be about old code.
// It cannot see a new file that no index knows.
func (x *Index) Fresh(root string) error {
	for _, f := range x.files {
		info, err := os.Stat(filepath.Join(root, f.path))
		if err != nil {
			return fmt.Errorf("index %s is stale, build it again: %w", f.index, err)
		}
		if info.ModTime().After(f.built) {
			return fmt.Errorf("index %s is stale, build it again: %s changed after it", f.index, f.path)
		}
	}

	return nil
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

// UsedIn counts the uses of the symbols in the other files.
func (x *Index) UsedIn(symbols []Symbol) map[string]int {
	uses := map[string]int{}
	for _, s := range symbols {
		for file, n := range x.uses[s.id] {
			if file != s.File {
				uses[file] += n
			}
		}
	}

	return uses
}
