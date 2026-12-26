package main

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Context renders the part of the norm around one term: its definition, links both ways, lifecycle,
// the rules about it, its code and the definitions of its neighbors. index is nil when the norm names no index.
func Context(norm Norm, index *Index, name string) string {
	t := norm.Terms[name]
	neighbors := map[string]bool{}

	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n%s\n", name, strings.TrimSpace(t.Is))
	if len(t.Banned) > 0 {
		fmt.Fprintf(&b, "\nNever call it: %s\n", strings.Join(t.Banned, ", "))
	}

	if len(t.Avoid) > 0 {
		fmt.Fprintf(&b, "\nWrong for it, right for something else: %s\n", strings.Join(t.Avoid, ", "))
	}

	var links []string
	for _, from := range sortedKeys(norm.Terms) {
		for _, link := range sortedKeys(norm.Terms[from].Links) {
			l := norm.Terms[from].Links[link]
			if from != name && l.To != name {
				continue
			}
			links = append(links, fmt.Sprintf("- %s %s %s (%s)\n", from, link, l.To, l.Count))
			neighbors[from], neighbors[l.To] = true, true
		}
	}
	if len(links) > 0 {
		fmt.Fprintf(&b, "\n## Links\n\n%s", strings.Join(links, ""))
	}

	if t.Lifecycle != nil {
		fmt.Fprintf(&b, "\n## Lifecycle\n\n%s", lifecycleText(*t.Lifecycle))
	}

	var about []string
	for _, id := range sortedKeys(norm.Rules) {
		rule := norm.Rules[id]
		if !slices.Contains(rule.About, name) {
			continue
		}
		about = append(about, fmt.Sprintf("- %s. %s\n", id, ruleText(rule)))
		for _, term := range rule.About {
			neighbors[term] = true
		}
	}
	if len(about) > 0 {
		fmt.Fprintf(&b, "\n## Must hold\n\n%s", strings.Join(about, ""))
	}

	if len(t.Code) > 0 {
		b.WriteString("\n## Code\n\n")
		for _, ref := range t.Code {
			fmt.Fprintf(&b, "- %s%s\n", ref, usedIn(index, ref))
		}
	}

	delete(neighbors, name)
	if len(neighbors) > 0 {
		fmt.Fprintf(&b, "\n## Neighbors\n\n%s", definitions(norm, sortedKeys(neighbors)))
	}

	return b.String()
}

// RuleContext renders one rule and the definitions of its terms.
func RuleContext(norm Norm, id string) string {
	rule := norm.Rules[id]

	return fmt.Sprintf("# %s\n\n%s\n\n## About\n\n%s", id, ruleText(rule), definitions(norm, rule.About))
}

func ruleText(rule Rule) string {
	text := strings.TrimSpace(rule.Text)
	for term, condition := range rule.Never {
		text += fmt.Sprintf(" (never %s: %s)", term, condition)
	}
	if rule.Untested != "" {
		text += " (untested: " + strings.TrimSpace(rule.Untested) + ")"
	}

	return text
}

func definitions(norm Norm, terms []string) string {
	var b strings.Builder
	for _, term := range terms {
		fmt.Fprintf(&b, "- %s: %s\n", term, strings.TrimSpace(norm.Terms[term].Is))
	}

	return b.String()
}

// shownUsers bounds the list of files, because a central type is used almost everywhere.
const shownUsers = 8

// usedIn names the files that use a symbol, the heaviest users first.
func usedIn(index *Index, ref string) string {
	if index == nil {
		return ""
	}
	symbols := index.Find(ref)
	if len(symbols) == 0 {
		return ": not in the index"
	}

	uses := index.UsedIn(symbols)
	files := slices.SortedFunc(maps.Keys(uses), func(a, b string) int {
		return cmp.Or(cmp.Compare(uses[b], uses[a]), cmp.Compare(a, b))
	})
	if len(files) == 0 {
		return ": no other file uses it"
	}

	text := fmt.Sprintf(": used in %d files: ", len(files))
	if len(files) <= shownUsers {
		return text + strings.Join(files, ", ")
	}

	return text + strings.Join(files[:shownUsers], ", ") + fmt.Sprintf(" and %d more", len(files)-shownUsers)
}

func lifecycleText(l Lifecycle) string {
	var b strings.Builder
	fmt.Fprintf(&b, "At the start, %s. An event changes nothing when none of its cases fits; the first that fits applies.\n\n", l.Start)
	for _, event := range sortedKeys(l.Events) {
		for _, c := range l.Events[event] {
			when := "always"
			if len(c.When) > 0 {
				when = "when " + c.When.String()
			}
			fmt.Fprintf(&b, "- %s: %s → %s\n", event, when, c.Set)
		}
	}
	return b.String()
}
