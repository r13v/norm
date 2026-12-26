package main

import (
	"io/fs"
	"regexp"
	"strings"
)

var (
	fence = regexp.MustCompile("^\\s*(```|~~~)")
	// ruleLine is a line that states a rule: "- ORD-2. text".
	ruleLine = regexp.MustCompile(`^- ([A-Z]{2,}-\d+(?:\.\d+)*)\. .`)
)

// docLine is one line of a document outside code blocks.
type docLine struct {
	File   string
	Number int
	Text   string
}

func readDocs(norm Norm, project fs.FS) ([]docLine, error) {
	files, err := expand(project, "docs", norm.Docs)
	if err != nil {
		return nil, err
	}

	var lines []docLine
	for _, file := range files {
		data, err := fs.ReadFile(project, file)
		if err != nil {
			return nil, err
		}

		inFence := false
		for i, text := range strings.Split(string(data), "\n") {
			if fence.MatchString(text) {
				inFence = !inFence
				continue
			}
			if !inFence {
				lines = append(lines, docLine{file, i + 1, text})
			}
		}
	}

	return lines, nil
}
