package main

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Context renders the part of the norm around one term: its definition, links both ways, lifecycles,
// the rules about it with their texts from the documents, its code and the definitions of its
// neighbors. index is nil when the norm names no index.
func Context(norm Norm, rules map[string]string, index *Index, name string) string {
	t := norm.Terms[name]
	neighbors := map[string]bool{}

	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n%s\n", name, strings.TrimSpace(t.Is))
	if len(t.Banned) > 0 {
		fmt.Fprintf(&b, "\nNever call it: %s\n", strings.Join(t.Banned, ", "))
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

	for _, lifecycle := range sortedKeys(norm.Lifecycles) {
		l := norm.Lifecycles[lifecycle]
		if !slices.Contains(l.About, name) {
			continue
		}
		fmt.Fprintf(&b, "\n## Lifecycle: %s\n\n%s", lifecycle, lifecycleText(l))
		for _, term := range l.About {
			neighbors[term] = true
		}
	}

	var about []string
	for _, id := range sortedKeys(norm.Invariants) {
		inv := norm.Invariants[id]
		if !slices.Contains(inv.About, name) {
			continue
		}
		rule := fmt.Sprintf("- %s. %s", id, rules[id])
		if inv.Untested != "" {
			rule += " (untested: " + strings.TrimSpace(inv.Untested) + ")"
		}
		about = append(about, rule+"\n")
		for _, term := range inv.About {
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
		b.WriteString("\n## Neighbors\n\n")
		for _, term := range sortedKeys(neighbors) {
			fmt.Fprintf(&b, "- %s: %s\n", term, strings.TrimSpace(norm.Terms[term].Is))
		}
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
	for _, id := range sortedKeys(l.Never) {
		for _, c := range l.Never[id] {
			fmt.Fprintf(&b, "- never (%s): %s\n", id, c)
		}
	}

	return b.String()
}
