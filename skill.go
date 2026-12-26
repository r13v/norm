package main

import (
	"embed"
	"fmt"
	"io/fs"
	"strings"
)

//go:embed skill
var skillFiles embed.FS

// Skill gives the guide for agents, or a file that the guide points to.
func Skill(name string) (string, error) {
	if name == "" {
		name = "SKILL.md"
	}
	data, err := fs.ReadFile(skillFiles, "skill/"+name)
	if err != nil {
		references, _ := fs.Glob(skillFiles, "skill/references/*")
		return "", fmt.Errorf("the skill has no %q, only %s", name, strings.ReplaceAll(strings.Join(references, ", "), "skill/", ""))
	}

	return string(data), nil
}
