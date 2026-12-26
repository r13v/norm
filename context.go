package main

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// Map renders the topics of the project and the terms of each.
func Map(norm Norm) string {
	var b strings.Builder
	b.WriteString("`norm context NAME` gives a topic, a term or a rule.\n")
	for _, topic := range norm.Topics {
		fmt.Fprintf(&b, "\n## %s\n\n", topic.Name)
		if topic.Is != "" {
			fmt.Fprintf(&b, "%s\n\n", strings.TrimSpace(topic.Is))
		}
		if len(topic.Terms) > 0 {
			fmt.Fprintf(&b, "Terms: %s\n", strings.Join(sortedKeys(topic.Terms), ", "))
		}
		fmt.Fprintf(&b, "Rules: %d\n", len(topic.Rules))
	}

	return b.String()
}

// TopicContext renders one topic: the definitions of its terms and its rules in full.
func TopicContext(norm Norm, topic Topic) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n", topic.Name)
	if topic.Is != "" {
		fmt.Fprintf(&b, "\n%s\n", strings.TrimSpace(topic.Is))
	}
	if len(topic.Terms) > 0 {
		fmt.Fprintf(&b, "\n## Terms\n\n%s", definitions(norm, sortedKeys(topic.Terms)))
	}
	if len(topic.Rules) > 0 {
		b.WriteString("\n## Must hold\n\n")
		for _, id := range sortedIDs(topic.Rules) {
			fmt.Fprintf(&b, "- %s. %s\n", id, ruleText(topic.Rules[id]))
		}
	}

	return b.String()
}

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

	var about, naming strings.Builder
	for _, id := range sortedIDs(norm.Rules) {
		rule := norm.Rules[id]
		_, limited := rule.Never[name]
		if limited || slices.Contains(rule.About, name) {
			fmt.Fprintf(&about, "- %s. %s\n", id, ruleText(rule))
			for _, term := range rule.About {
				neighbors[term] = true
			}
		} else if slices.Contains(termsIn(norm, rule.Text), name) {
			fmt.Fprintf(&naming, "- %s. %s\n", id, beginning(rule.Text))
		}
	}
	if about.Len() > 0 {
		fmt.Fprintf(&b, "\n## Must hold\n\n%s", about.String())
	}
	if naming.Len() > 0 {
		fmt.Fprintf(&b, "\n## Rules that name it\n\nThe beginning of each; `norm context ID` gives the rule.\n\n%s", naming.String())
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
	terms := slices.Concat(rule.About, sortedKeys(rule.Never), termsIn(norm, rule.Text))
	slices.Sort(terms)
	text := fmt.Sprintf("# %s\n\n%s\n", id, ruleText(rule))
	if len(terms) > 0 {
		text += "\n## Terms\n\n" + definitions(norm, slices.Compact(terms))
	}

	return text
}

// sortedIDs puts ORD-2 before ORD-10.
func sortedIDs(rules map[string]Rule) []string {
	numbers := func(text string) (all []int) {
		for _, part := range strings.Split(text, ".") {
			n, _ := strconv.Atoi(part)
			all = append(all, n)
		}
		return all
	}

	return slices.SortedFunc(maps.Keys(rules), func(a, b string) int {
		prefixA, restA, _ := strings.Cut(a, "-")
		prefixB, restB, _ := strings.Cut(b, "-")

		return cmp.Or(cmp.Compare(prefixA, prefixB), slices.Compare(numbers(restA), numbers(restB)))
	})
}

// termsIn finds the terms that a text names. In "order line" it finds the term Order line, not Order.
func termsIn(norm Norm, text string) []string {
	names := sortedKeys(norm.Terms)
	slices.SortStableFunc(names, func(a, b string) int { return len(b) - len(a) })

	var found []string
	for _, name := range names {
		at := findWord(wordPattern(name), text)
		if len(at) == 0 {
			continue
		}
		found = append(found, name)
		for _, span := range slices.Backward(at) {
			text = text[:span[0]] + "." + text[span[1]:]
		}
	}

	return found
}

// shownWords is enough to tell what a rule is about.
const shownWords = 16

func beginning(text string) string {
	words := strings.Fields(text)
	if len(words) <= shownWords {
		return strings.Join(words, " ")
	}

	return strings.Join(words[:shownWords], " ") + " …"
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
