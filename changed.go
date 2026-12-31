package main

import (
	"errors"
	"fmt"
	"math"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// changedLines gives the changed ranges of lines by file. Nil means that every line counts.
type changedLines map[string][]lineRange

type lineRange struct{ first, last int }

func (c changedLines) has(file string, first, last int) bool {
	return c == nil || slices.ContainsFunc(c[file], func(r lineRange) bool {
		return r.first <= last && first <= r.last
	})
}

// linesChangedSince asks Git for the lines that differ from the point where the branch left rev,
// uncommitted ones and new files included. When there are several such points, as for a car of a
// merge train, Git names one of them: `git diff --merge-base` refuses to.
func linesChangedSince(root, rev string) (changedLines, error) {
	base, err := git(root, "merge-base", "HEAD", rev)
	if err != nil {
		return nil, err
	}
	diff, err := git(root, "diff", "--relative", "--unified=0", "--no-color", "--no-ext-diff",
		"--src-prefix=a/", "--dst-prefix=b/", strings.TrimSpace(base), "--")
	if err != nil {
		return nil, err
	}
	changed, err := parseDiff(diff)
	if err != nil {
		return nil, err
	}

	untracked, err := git(root, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	for _, file := range strings.Split(untracked, "\x00") {
		changed[file] = []lineRange{{1, math.MaxInt}}
	}

	return changed, nil
}

var hunk = regexp.MustCompile(`^@@ -\d+(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

// parseDiff reads a diff without context lines. It skips the text of each hunk by its length,
// because a changed line can look like a header.
func parseDiff(diff string) (changedLines, error) {
	changed := changedLines{}
	file := ""
	lines := strings.Split(diff, "\n")
	for i := 0; i < len(lines); i++ {
		if name, ok := strings.CutPrefix(lines[i], "+++ "); ok {
			// Git quotes a name with special characters, and ends one with a space by a tab.
			if strings.HasPrefix(name, `"`) {
				unquoted, err := strconv.Unquote(name)
				if err != nil {
					return nil, fmt.Errorf("git diff: file name %s: %w", name, err)
				}
				name = unquoted
			}
			file = strings.TrimPrefix(strings.TrimSuffix(name, "\t"), "b/")
			continue
		}
		m := hunk.FindStringSubmatch(lines[i])
		if m == nil {
			continue
		}
		removed, first, added := count(m[1]), count(m[2]), count(m[3])
		if added > 0 {
			changed[file] = append(changed[file], lineRange{first, first + added - 1})
		}
		for left := removed + added; left > 0 && i+1 < len(lines); i++ {
			// "\ No newline at end of file" is not a line of the file.
			if !strings.HasPrefix(lines[i+1], "\\") {
				left--
			}
		}
	}

	return changed, nil
}

// count reads a number of a hunk header, where a missing one means 1.
func count(digits string) int {
	if digits == "" {
		return 1
	}
	n, _ := strconv.Atoi(digits)

	return n
}

func git(root string, args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-C", root, "-c", "core.quotePath=false"}, args...)...).Output()
	if failed, ok := errors.AsType[*exec.ExitError](err); ok {
		return "", fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(string(failed.Stderr)))
	}
	if err != nil {
		return "", err
	}

	return string(out), nil
}
