package main

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var yamlBlock = regexp.MustCompile("(?s)```yaml( topic)?\n(.*?)```")

// The examples teach the format, so each must load, and break only what its text says.
func TestTheExamplesOfTheDocumentsWork(t *testing.T) {
	breaks := "rule ORD-4 breaks: (freeze: off, status: none) → freeze sales → open → resume → (freeze: on, status: active)"
	for file, want := range map[string]int{"README.md": 1, "skill/references/norm-yaml.md": 3} {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), breaks) {
			t.Errorf("%s does not show the path that breaks ORD-4", file)
		}
		blocks := yamlBlock.FindAllStringSubmatch(string(data), -1)
		if len(blocks) != want {
			t.Errorf("%s: %d examples, want %d", file, len(blocks), want)
		}
		for _, block := range blocks {
			root := t.TempDir()
			main, topic := block[2], "is: A topic.\n"
			if block[1] != "" {
				main, topic = "include: [\"norm/*.yaml\"]\n", block[2]
			}
			if err := os.Mkdir(filepath.Join(root, "norm"), 0o755); err != nil {
				t.Fatal(err)
			}
			for name, text := range map[string]string{"norm.yaml": main, "norm/billing.yaml": topic} {
				if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			norm, err := Load(root, filepath.Join(root, "norm.yaml"))
			if err != nil {
				t.Errorf("%s: %v in\n%s", file, err, block[2])
				continue
			}
			problems := strings.Join(CheckModel(norm), "\n")
			if strings.Contains(block[2], "ORD-4") {
				if problems != breaks {
					t.Errorf("%s: got %q, want %q", file, problems, breaks)
				}
			} else if problems != "" {
				t.Errorf("%s: %s in\n%s", file, problems, block[2])
			}
		}
	}
}

func TestTheExampleOfAModelBreaksAsWritten(t *testing.T) {
	data, err := os.ReadFile("skill/references/norm-yaml.md")
	if err != nil {
		t.Fatal(err)
	}
	example := regexp.MustCompile("(?s)```tla\n(.*?)```.*?```cfg\n(.*?)```.*?\n(    rule JOB-1 breaks.*?)\n\n").FindStringSubmatch(string(data))
	if example == nil {
		t.Fatal("no example of a model")
	}
	out, err := runIn(modelProject(t, example[1], example[2]), "check")
	want := strings.ReplaceAll(strings.TrimPrefix(example[3], "    "), "\n    ", "\n") + "\n1 problems\n"
	if err != errProblems || out != want {
		t.Errorf("err %v, got:\n%s\nwant:\n%s", err, out, want)
	}
}

func TestTheSkillNamesEachReference(t *testing.T) {
	var guide bytes.Buffer
	if err := run([]string{"skill"}, &guide); err != nil {
		t.Fatal(err)
	}
	references, err := fs.Glob(skillFiles, "skill/references/*")
	if err != nil || len(references) == 0 {
		t.Fatal(references, err)
	}
	for _, path := range references {
		name := strings.TrimPrefix(path, "skill/")
		if !strings.Contains(guide.String(), "`norm skill "+name+"`") {
			t.Errorf("the guide does not name %s", name)
		}
		var reference bytes.Buffer
		if err := run([]string{"skill", name}, &reference); err != nil || reference.Len() == 0 {
			t.Errorf("%s: %d bytes, %v", name, reference.Len(), err)
		}
	}
	if err := run([]string{"skill", "nope.md"}, &guide); err == nil || !strings.Contains(err.Error(), "references/norm-yaml.md") {
		t.Errorf("an unknown file: %v", err)
	}
}

func TestTheUsageIsAnAnswerNotAnError(t *testing.T) {
	for _, args := range [][]string{nil, {"help"}, {"--help"}, {"check", "-h"}} {
		var out bytes.Buffer
		if err := run(args, &out); err != nil || out.String() != usage {
			t.Errorf("%q: %v, %q", args, err, out.String())
		}
	}
	for _, args := range [][]string{{"bogus"}, {"check", "one"}, {"check", "-bogus"}, {"context", "-since", "main"}} {
		var out bytes.Buffer
		if err := run(args, &out); err == nil || out.Len() > 0 {
			t.Errorf("%q: %v, %q", args, err, out.String())
		}
	}
}
