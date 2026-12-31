package main

import (
	"cmp"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Map renders the topics of the project and the terms of each.
func Map(norm Norm) string {
	var b strings.Builder
	b.WriteString("`norm context NAME` gives a topic, a term, a rule, or a file or folder of the project.\n")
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
	fmt.Fprintf(&b, "# %s\n\nDefined in: %s\n", topic.Name, topic.File)
	if topic.Is != "" {
		fmt.Fprintf(&b, "\n%s\n", strings.TrimSpace(topic.Is))
	}
	if len(topic.Terms) > 0 {
		fmt.Fprintf(&b, "\n## Terms\n\n%s", definitions(norm, sortedKeys(topic.Terms)))
	}
	if len(topic.Rules) > 0 {
		fmt.Fprintf(&b, "\n## Must hold\n\n%s", ruleList(norm, sortedIDs(topic.Rules)))
	}

	return b.String()
}

// Context renders the part of the norm around one term: its definition, links both ways, lifecycle,
// the rules about it, its code and the definitions of its neighbors. index is nil when the norm names no code.
func Context(norm Norm, index *Index, name string) string {
	t := norm.Terms[name]
	neighbors := map[string]bool{}

	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n%s\n\nDefined in: %s\n", name, strings.TrimSpace(t.Is), t.Place)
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
	if text := naming.String(); len(text) > shownText {
		fmt.Fprintf(&b, "\n## Rules that name it\n\n%d, too many to list. Add a word: `norm context \"%s WORD\"`.\n", strings.Count(text, "\n"), name)
	} else if text != "" {
		fmt.Fprintf(&b, "\n## Rules that name it\n\n%s\n\n%s", beginnings, text)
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

// RuleContext renders one rule, the definitions of its terms and the tests and models that name it.
func RuleContext(norm Norm, named testNames, models []model, id string) string {
	rule := norm.Rules[id]
	terms := slices.Concat(rule.About, sortedKeys(rule.Never), termsIn(norm, rule.Text))
	slices.Sort(terms)
	text := fmt.Sprintf("# %s\n\n%s\n\nDefined in: %s\n", id, ruleText(rule), rule.Place)
	if len(terms) > 0 {
		text += "\n## Terms\n\n" + definitions(norm, slices.Compact(terms))
	}
	if len(named[id]) > 0 {
		text += "\n## Tests\n\n"
		for _, place := range named[id] {
			text += "- " + place.String() + "\n"
		}
	}
	places := ""
	for _, m := range models {
		for _, name := range sortedKeys(m.rules) {
			if slices.Contains(m.rules[name], id) {
				places += fmt.Sprintf("- %s:%d: %s\n", m.file, m.lines[name], name)
			}
		}
	}
	if places != "" {
		text += "\n## Models\n\n" + places
	}

	return text
}

// shownText bounds a list of rules, in bytes. The shell tool of an agent cuts an output of about 30000.
const shownText = 12000

const beginnings = "The beginning of each; `norm context ID` gives the rule."

// PathContext renders what the norm says about a file or a folder: the terms whose code is there, the
// terms whose code it uses, and the rules that tests name: its own tests, and then the others that
// import it.
func PathContext(norm Norm, project fs.FS, place string) (string, error) {
	named, _, _, err := readTests(norm, newRuleIDs(norm), project)
	if err != nil {
		return "", err
	}
	index, err := BuildIndex(norm, project)
	if err != nil {
		return "", err
	}

	var terms, used, own, other []string
	for _, name := range sortedKeys(norm.Terms) {
		if slices.ContainsFunc(norm.Terms[name].Code, func(ref string) bool {
			file, _, _ := strings.Cut(ref, "#")
			return within(file, place)
		}) {
			terms = append(terms, name)
		} else if index != nil && slices.ContainsFunc(norm.Terms[name].Code, func(ref string) bool { return index.usedWithin(ref, place) }) {
			used = append(used, name)
		}
	}
	users := map[string]bool{}
	if index != nil {
		users = index.UsersOf(place)
	}
	for _, id := range sortedIDs(norm.Rules) {
		switch {
		case slices.ContainsFunc(named[id], func(p testPlace) bool { return ownTest(p.File, place) }):
			own = append(own, id)
		case slices.ContainsFunc(named[id], func(p testPlace) bool { return users[p.File] }):
			other = append(other, id)
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n", place)
	if len(terms)+len(used)+len(own)+len(other) == 0 {
		b.WriteString("\nNo term names its code or the code that it uses, and no test of it names a rule.\n")
	}
	if len(terms) > 0 {
		fmt.Fprintf(&b, "\n## Terms\n\n%s", definitions(norm, terms))
	}
	if len(used) > 0 {
		fmt.Fprintf(&b, "\n## Terms that it uses\n\n%s\n`norm context TERM` gives the rules of a term.\n", definitions(norm, used))
	}
	if len(own) > 0 {
		fmt.Fprintf(&b, "\n## Rules of its own tests\n\n%s", ruleList(norm, own))
	}
	if len(other) > 0 {
		list := ruleList(norm, other)
		if b.Len()+len(list) > shownText {
			list = "Too many to show; `norm context ID` gives a rule.\n\n" + strings.Join(other, ", ") + "\n"
		}
		fmt.Fprintf(&b, "\n## Rules of other tests that use it\n\n%s", list)
	}

	return b.String(), nil
}

// ChangedRules renders the rules of the own tests of the changed files, for the end of a change:
// the text reaches its author without a question. It gives nothing when there are none.
func ChangedRules(norm Norm, project fs.FS, files []string) (string, error) {
	named, _, _, err := readTests(norm, newRuleIDs(norm), project)
	if err != nil {
		return "", err
	}

	var ids []string
	for _, id := range sortedIDs(norm.Rules) {
		if slices.ContainsFunc(named[id], func(p testPlace) bool {
			return slices.ContainsFunc(files, func(file string) bool { return file != "" && ownTest(p.File, file) })
		}) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return "", nil
	}

	return "The changed files have tests of these rules. Does the change keep each rule?\n" + ruleList(norm, ids), nil
}

var testMark = regexp.MustCompile(`^test_|[._]test$|\.spec$`)

// ownTest says whether a test lies in the place or stands beside it with its name, as close.test.ts beside close.ts.
func ownTest(test, place string) bool {
	stem := func(file string) string { return strings.TrimSuffix(path.Base(file), path.Ext(file)) }
	name := stem(test)

	return within(test, place) ||
		path.Dir(test) == path.Dir(place) && testMark.MatchString(name) && testMark.ReplaceAllString(name, "") == stem(place)
}

// ruleList gives the rules in full, or the beginning of each when the list is too long.
func ruleList(norm Norm, ids []string) string {
	var full, short strings.Builder
	for _, id := range ids {
		fmt.Fprintf(&full, "- %s. %s\n", id, ruleText(norm.Rules[id]))
		fmt.Fprintf(&short, "- %s. %s\n", id, beginning(norm.Rules[id].Text))
	}
	if full.Len() > shownText {
		return beginnings + "\n\n" + short.String()
	}

	return full.String()
}

// Search renders the terms and rules that contain each word of a query, in the singular or the plural.
// It gives nothing when there are none.
func Search(norm Norm, query string) string {
	var words []*regexp.Regexp
	for _, word := range strings.Fields(query) {
		// The pattern adds the plural itself.
		words = append(words, wordPattern(strings.TrimSuffix(word, "s")))
	}
	contains := func(text string) bool {
		return !slices.ContainsFunc(words, func(word *regexp.Regexp) bool { return len(findWord(word, text)) == 0 })
	}

	var terms, rules []string
	for _, name := range sortedKeys(norm.Terms) {
		t := norm.Terms[name]
		if contains(strings.Join(append([]string{name, t.Is}, t.Avoid...), "\n")) {
			terms = append(terms, name)
		}
	}
	for _, id := range sortedIDs(norm.Rules) {
		if contains(ruleText(norm.Rules[id])) {
			rules = append(rules, id)
		}
	}
	if len(words) == 0 || len(terms)+len(rules) == 0 {
		return ""
	}

	text := fmt.Sprintf("# Search: %s\n\nNo topic, term, rule or file has this name. These contain it.\n", query)
	if len(terms) > 0 {
		text += "\n## Terms\n\n" + definitions(norm, terms)
	}
	if len(rules) > 0 {
		text += "\n## Rules\n\n" + ruleList(norm, rules)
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
	if len(index.Find(ref)) == 0 {
		return ": not found"
	}
	file, name, _ := strings.Cut(ref, "#")
	// Imports say nothing about the users of a member.
	if strings.Contains(name, ".") {
		return ""
	}

	uses := index.UsedIn(file, name)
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
	fmt.Fprintf(&b, "At the start, %s. An event changes nothing when none of its cases fits; the first that fits applies.\n", l.Start)
	if l.End != nil {
		fmt.Fprintf(&b, "It can end when %s. Each state has a way to an end.\n", l.End)
	}
	b.WriteString("\n")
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

// rulesUnder gives the rules whose ID begins with a name: the parts of "ORD-2", or all rules of
// "ORD". The letters alone must be capital: "ord" is a word to search for.
func (n Norm) rulesUnder(name string) []string {
	start := strings.ToUpper(name) + "."
	if !ruleID.MatchString(strings.ToUpper(name)) {
		if !ruleID.MatchString(name + "-1") {
			return nil
		}
		start = name + "-"
	}

	return slices.DeleteFunc(sortedIDs(n.Rules), func(id string) bool { return !strings.HasPrefix(id, start) })
}
