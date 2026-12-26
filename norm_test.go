package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/scip-code/scip/bindings/go/scip"
	"google.golang.org/protobuf/proto"
)

const good = `
docs: ["docs/*.md"]
tests: [{ files: "**/*_test.go", mark: 'rules\([^)]*\)' }]
index: [code.scip]
except:
  - { word: case, phrase: in any case, because: Plain English. }
  - { word: case, in: "src/old/*", because: History. }
terms:
  Order:
    is: What a customer buys.
    banned: [case, покупка]
    avoid: [basket]
    code: ["src/order.ts#Order", "src/order.ts#Order.close"]
    lifecycle:
      replay: pkg/a_test.go
      start: { freeze: "off", status: active }
      events:
        freeze:
          - { when: { status: active }, set: { freeze: "on", status: paused } }
          - { set: { freeze: "on" } }
        close:
          - { when: { status: [active, paused] }, set: { status: closed } }
  Item:
    is: One product in it.
    links:
      belongs to: { to: Order, count: "1" }
rules:
  ORD-1:
    text: While sales are frozen, no order is active.
    about: [Order, Item]
    never: { Order: { freeze: "on", status: active } }
`

const goodTest = "rules(1,\n\"ORD-1\")\n"

const goodDoc = "A freeze pauses orders (ORD-1).\n" +
	"- UTF-8 is no rule.\n" +
	"In any case, an order closes. In code it is `case`.\n" +
	"```\ncase 1\n```\n" +
	"A showcase, a use-case and a case_id are fine: https://x.test/case\n"

// symbol is one definition for the test index: a SCIP descriptor, its line and its comment.
type symbol struct {
	file, descriptor, comment string
	line                      int32
	usedIn                    []string
}

var goodCode = []symbol{
	{file: "src/order.ts", descriptor: "Order#", comment: "An order.", line: 0, usedIn: []string{"src/order.ts", "src/b.ts", "src/b.ts", "src/a.ts"}},
	{file: "src/order.ts", descriptor: "Order#close().", line: 2},
	{file: "src/old/one.ts", descriptor: "openCase().", comment: "Opens a case."},
	{file: "src/a.ts", descriptor: "showcase0:"},
	{file: "src/b.ts", descriptor: "b."},
}

func writeIndex(t *testing.T, path string, symbols []symbol) {
	t.Helper()
	docs := map[string]*scip.Document{}
	doc := func(file string) *scip.Document {
		if docs[file] == nil {
			docs[file] = &scip.Document{RelativePath: file}
		}
		return docs[file]
	}
	for _, s := range symbols {
		id := "scip-typescript npm x 1 src/`" + filepath.Base(s.file) + "`/" + s.descriptor
		info := &scip.SymbolInformation{Symbol: id, Documentation: []string{"```ts\ntype T = `a${string}\nvar case\n```"}}
		if s.comment != "" {
			info.Documentation = append(info.Documentation, s.comment)
		}
		doc(s.file).Symbols = append(doc(s.file).Symbols, info)
		doc(s.file).Occurrences = append(doc(s.file).Occurrences, &scip.Occurrence{
			Symbol: id, Range: []int32{s.line, 0, 1}, SymbolRoles: int32(scip.SymbolRole_Definition),
		})
		for _, user := range s.usedIn {
			doc(user).Occurrences = append(doc(user).Occurrences, &scip.Occurrence{Symbol: id, Range: []int32{9, 0, 1}})
		}
	}

	index := &scip.Index{}
	for _, d := range docs {
		index.Documents = append(index.Documents, d)
	}
	data, err := proto.Marshal(index)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// project writes a project with one document and one test file.
func project(t *testing.T, norm, doc, test string, code []symbol) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{"norm.yaml": norm, "docs/a.md": doc, "pkg/a_test.go": test, "pkg/b_test.go": "// nothing"}
	for _, s := range code {
		files[s.file] = ""
	}
	for name, body := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeIndex(t, filepath.Join(root, "code.scip"), code)

	return root
}

func runIn(root string, args ...string) (string, error) {
	var out bytes.Buffer
	err := run(append([]string{args[0], "-root", root}, args[1:]...), &out)

	return out.String(), err
}

func runNorm(t *testing.T, norm, doc, test string, args ...string) (string, error) {
	t.Helper()

	return runIn(project(t, norm, doc, test, goodCode), args...)
}

func TestCheckAcceptsAConsistentNorm(t *testing.T) {
	out, err := runNorm(t, good, goodDoc, goodTest, "check")
	if err != nil || out != "ok: 2 terms, 1 rules, 0 untested\n" {
		t.Fatalf("err %v, out:\n%s", err, out)
	}
}

const lifecycleProblem = `term "Order": lifecycle: `

func TestCheckReportsExactlyTheBrokenPart(t *testing.T) {
	for name, c := range map[string]struct{ old, new, doc, test, want string }{
		"link to an unknown term":     {old: "to: Order", new: "to: Incident", want: `term "Item": link "belongs to" goes to unknown term "Incident"`},
		"unknown count":               {old: `count: "1"`, new: "count: many", want: `term "Item": link "belongs to" has count "many", want one of 1, 0..1, 0..n, 1..n`},
		"missing count":               {old: `, count: "1"`, new: "", want: `term "Item": link "belongs to" has count "", want one of 1, 0..1, 0..n, 1..n`},
		"no definition":               {old: "is: One product in it.", new: `is: ""`, want: `term "Item": no definition`},
		"terms differ by case":        {old: "  Item:\n", new: "  order: { is: Twin. }\n  Item:\n", want: `term "order": differs from "Order" only by case`},
		"banned word is a term":       {old: "terms:\n", new: "terms:\n  Case: { is: A twin. }\n", want: `term "Order": banned word "case" already belongs to "Case"`},
		"word banned by two terms":    {old: "is: One product in it.", new: "is: One product in it.\n    banned: [case]", want: `term "Order": banned word "case" already belongs to "Item"`},
		"broken rule":                 {old: "        close:\n", new: "        restart: [{ set: { status: active } }]\n        close:\n", want: `rule ORD-1 breaks: (freeze: off, status: active) → freeze → restart → (freeze: on, status: active)`},
		"rule broken at the start":    {old: "start: { freeze: \"off\"", new: "start: { freeze: [\"off\", \"on\"]", want: `rule ORD-1 breaks: (freeze: on, status: active) → (freeze: on, status: active)`},
		"case that never applies":     {old: "        close:\n", new: "        close:\n          - { when: { freeze: \"on\", status: active }, set: { status: closed } }\n", want: lifecycleProblem + `event "close", case 1 never applies`},
		"mistyped value":              {old: "[active, paused]", new: "[active, pused]", want: lifecycleProblem + `event "close", case 1: "status" is never "pused"`},
		"mistyped value in never":     {old: "never: { Order: { freeze: \"on\"", new: "never: { Order: { freeze: \"yes\"", want: `rule ORD-1: never: "freeze" is never "yes"`},
		"unknown variable":            {old: "- { when: { status: [", new: "- { when: { mod: [", want: lifecycleProblem + `event "close", case 1: unknown variable "mod"`},
		"variable without a start":    {old: "set: { status: closed }", new: "set: { status: closed, by: you }", want: lifecycleProblem + `event "close", case 1: sets "by", which has no start value`},
		"case without an effect":      {old: ", set: { status: closed }", new: "", want: lifecycleProblem + `event "close", case 1: sets nothing`},
		"blank start value":           {old: "start: { freeze: \"off\"", new: "start: { x: \"\", freeze: \"off\"", want: lifecycleProblem + `start: "x" has no value`},
		"no start":                    {old: "start: { freeze: \"off\", status: active }", new: "start: {}", want: lifecycleProblem + "no start"},
		"never with no term":          {old: "{ Order: { freeze: \"on\", status: active } }", new: "{}", want: "rule ORD-1: never names 0 terms, want one"},
		"never without a condition":   {old: "{ freeze: \"on\", status: active } }\n", new: "{} }\n", want: "rule ORD-1: never: empty condition"},
		"never of two terms":          {old: "status: active } }\n", new: "status: active }, Item: { a: b } }\n", want: "rule ORD-1: never names 2 terms, want one"},
		"never without a lifecycle":   {old: "never: { Order:", new: "never: { Item:", want: `rule ORD-1: never names "Item", which has no lifecycle`},
		"empty when":                  {old: "- { set: { freeze: \"on\" } }", new: "- { when: {}, set: { freeze: \"on\" } }", want: lifecycleProblem + `event "freeze", case 2: empty condition`},
		"empty list of values":        {old: "[active, paused]", new: "[]", want: lifecycleProblem + `event "close", case 1: "status" has no value`},
		"banned word in an event":     {old: "        close:\n", new: "        close case:\n", want: lifecycleProblem + `"close case": "case" is banned, use "Order"`},
		"banned word in a value":      {old: "set: { status: closed }", new: "set: { status: closed case }", want: lifecycleProblem + `"closed case": "case" is banned, use "Order"`},
		"no events":                   {old: good[strings.Index(good, "      events:"):strings.Index(good, "  Item:")], new: "", want: lifecycleProblem + "no events"},
		"event without cases":         {old: "        close:\n", new: "        open: []\n        close:\n", want: lifecycleProblem + `event "open" has no cases`},
		"empty reason":                {old: "replay: pkg/a_test.go", new: "untested: \" \"", want: lifecycleProblem + "no replay test"},
		"lifecycle without a replay":  {old: "      replay: pkg/a_test.go\n", new: "", want: lifecycleProblem + "no replay test"},
		"stale untested lifecycle":    {old: "    lifecycle:\n", new: "    lifecycle:\n      untested: Later.\n", want: lifecycleProblem + "marked untested, but has a replay test"},
		"replay outside the tests":    {old: "pkg/a_test.go", new: "docs/a.md", want: lifecycleProblem + `replay "docs/a.md" is not one of the tests`},
		"avoided word is banned":      {old: "avoid: [basket]", new: "avoid: [Case]", want: `term "Order": avoid "Case" is its own name or banned word`},
		"empty word to avoid":         {old: "avoid: [basket]", new: "avoid: [\" \"]", want: `term "Order": empty word to avoid`},
		"rule stated in a document":   {doc: goodDoc + "- API-1. An order has an ID.", want: "docs/a.md:8: states API-1, which belongs in the norm"},
		"rule about an unknown":       {old: "about: [Order, Item]", new: "about: [Order, Run]", want: `rule ORD-1: about unknown term "Run"`},
		"rule without a text":         {old: "text: While sales are frozen, no order is active.", new: "text: \" \"", want: "rule ORD-1: no text"},
		"malformed rule ID":           {old: "rules:\n", new: "rules:\n  freeze: { text: Text., untested: Later. }\n", want: `rule "freeze": ID must look like ABC-1`},
		"rule names an unknown one":   {old: "While sales are frozen", new: "Unlike ORD-7, while sales are frozen", want: "rule ORD-1: names unknown rule ORD-7"},
		"banned word in a rule":       {old: "no order is active.", new: "no case is active.", want: `rule ORD-1: "case" is banned, use "Order"`},
		"text copied to a document":   {doc: goodDoc + "- ORD-1. While sales are frozen, no order is active.", want: "docs/a.md:8: states ORD-1, whose text is in the norm"},
		"document names an old rule":  {doc: goodDoc + "See ORD-9.", want: "docs/a.md:8: names unknown rule ORD-9"},
		"unknown code":                {old: "#Order.close", new: "#Order.shut", want: `term "Order": no code src/order.ts#Order.shut`},
		"code without a name":         {old: "#Order.close", new: "", want: `term "Order": no code src/order.ts`},
		"exception for a free word":   {old: "word: case, phrase: in any case", new: "word: run, phrase: in any run", doc: "Text.", want: `except 1: no term bans "run"`},
		"exception without a reason":  {old: "because: Plain English.", new: "", doc: "Text.", want: "except 1: no because"},
		"exception for everything":    {old: "phrase: in any case, ", new: "", doc: "Text.", want: "except 1: needs in or phrase"},
		"exception with a bad glob":   {old: "phrase: in any case", new: "in: \"[\"", doc: "Text.", want: `except 1: bad glob "["`},
		"phrase without the word":     {old: "in any case", new: "in any way", doc: "Text.", want: `except 1: phrase "in any way" does not contain "case"`},
		"unused exception":            {doc: "Text.", want: `except "case" (in "", phrase "in any case"): allows nothing, remove it`},
		"word next to its exception":  {doc: goodDoc + "In any case the case closes.", want: `docs/a.md:8: "case" is banned, use "Order"`},
		"banned word in a definition": {old: "One product in it.", new: "One product of a case.", want: `term "Item": "case" is banned, use "Order"`},
		"banned word in a document":   {doc: goodDoc + "The Cases close.", want: `docs/a.md:8: "case" is banned, use "Order"`},
		"banned Cyrillic word":        {doc: goodDoc + "Это покупка.", want: `docs/a.md:8: "покупка" is banned, use "Order"`},
		"rule without a test":         {test: "// ORD-1\nrules(\"ORD-2.1\")", old: "rules:\n", new: "rules:\n  ORD-2.1: { text: Text. }\n", want: "rule ORD-1: no test names it"},
		"test names a removed rule":   {test: goodTest + "// ORD-9", want: "pkg/a_test.go:3: names unknown rule ORD-9"},
		"a longer ID is another rule": {test: goodTest + "// ORD-1.2", want: "pkg/a_test.go:3: names unknown rule ORD-1.2"},
		"stale untested mark":         {old: "    about: [Order, Item]", new: "    untested: Too slow.\n    about: [Order, Item]", want: "rule ORD-1: marked untested, but a test names it"},
	} {
		t.Run(name, func(t *testing.T) {
			if c.old != "" && !strings.Contains(good, c.old) {
				t.Fatalf("the good norm has no %q", c.old)
			}
			doc, test := goodDoc, goodTest
			if c.doc != "" {
				doc = c.doc
			}
			if c.test != "" {
				test = c.test
			}

			out, err := runNorm(t, strings.Replace(good, c.old, c.new, 1), doc, test, "check")
			if !errors.Is(err, errProblems) || out != c.want+"\n1 problems\n" {
				t.Fatalf("err %v, want %s, out:\n%s", err, c.want, out)
			}
		})
	}
}

func TestCheckAcceptsAnUntestedRuleWithAReason(t *testing.T) {
	norm := strings.Replace(good, "tests: [", "tests: [{ files: pkg/b_test.go }, ", 1) + "    untested: Too slow.\n" + "  ORD-2: { text: A rule about no term. }\n"
	if out, err := runNorm(t, norm, goodDoc, "rules(\"ORD-2\")", "check"); err != nil {
		t.Fatalf("err %v, out:\n%s", err, out)
	}
}

func TestCheckRefusesAFileItCannotTrust(t *testing.T) {
	for name, c := range map[string]struct{ old, new, want string }{
		"unknown key":           {"banned:", "baned:", "baned"},
		"repeated term":         {"  Item:\n", "  Order: { is: Twin. }\n  Item:\n", "Order"},
		"blank condition":       {"- { set: { freeze: \"on\" } }", "- { when: , set: { freeze: \"on\" } }", "rms → Order → lifecycle → events → freeze → item 2 → when has no value"},
		"blank value":           {"set: { status: closed }", "set: { status: }", "set → status has no value"},
		"blank never":           {"never: { Order: { freeze: \"on\", status: active } }", "never:", "rules → ORD-1 → never has no value"},
		"blank banned word":     {"[case, покупка]", "[case, ]\n    x:", "x has no value"},
		"number in a list":      {"status: [active, paused]", "status: [active, 1.10]", "value 1.1 is not text"},
		"number in set":         {"set: { status: closed }", "set: { status: 1.10 }", "value 1.1 is not text"},
		"repeated variable":     {"set: { status: closed }", "set: { status: closed, status: active }", "status"},
		"unknown key in a case": {"- { set: { freeze: \"on\" } }", "- { sets: { freeze: \"on\" } }", "sets"},
		"removed key":           {"    banned:", "    starts: [active]\n    banned:", "starts"},
		"glob without a match":  {"docs/*.md", "doc/*.md", "matches no file"},
		"include of nothing":    {"docs:", "include: [\"parts/*.yaml\"]\ndocs:", "include: \"parts/*.yaml\" matches no file"},
		"tests without a match": {"**/*_test.go", "**/*.spec.ts", "matches no file"},
		"broken mark":           {"[^)]*", "[^", "mark: error parsing regexp"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := runNorm(t, strings.Replace(good, c.old, c.new, 1), goodDoc, goodTest, "check")
			if err == nil || errors.Is(err, errProblems) || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want an error with %q, got %v", c.want, err)
			}
		})
	}
}

func TestContextGivesTheTermAndItsSurroundings(t *testing.T) {
	out, err := runNorm(t, good, goodDoc, "", "context", "order")
	want := `# Order

What a customer buys.

Never call it: case, покупка

Wrong for it, right for something else: basket

## Links

- Item belongs to Order (1)

## Lifecycle

At the start, freeze is off and status is active. An event changes nothing when none of its cases fits; the first that fits applies.

- close: when status is active or paused → status: closed
- freeze: when status is active → freeze: on, status: paused
- freeze: always → freeze: on

## Must hold

- ORD-1. While sales are frozen, no order is active. (never Order: freeze is on and status is active)

## Code

- src/order.ts#Order: used in 2 files: src/b.ts, src/a.ts
- src/order.ts#Order.close: no other file uses it

## Neighbors

- Item: One product in it.
`
	if err != nil || out != want {
		t.Fatalf("err %v, out:\n%s", err, out)
	}
}

func TestContextGivesARuleAndItsTerms(t *testing.T) {
	out, err := runNorm(t, good, goodDoc, "", "context", "ord-1")
	want := `# ORD-1

While sales are frozen, no order is active. (never Order: freeze is on and status is active)

## Terms

- Item: One product in it.
- Order: What a customer buys.
`
	if err != nil || out != want {
		t.Fatalf("err %v, out:\n%s", err, out)
	}
}

func TestContextFindsTheRulesThatNameTheTerm(t *testing.T) {
	norm := strings.Replace(good, "  Item:\n", "  Order line: { is: One row. }\n  Item:\n", 1) + `
  ORD-2: { text: "An order line has one item, and one two three four five six seven eight nine ten." }
  ORD-3: { text: Orders close. }
`
	for name, want := range map[string]string{
		"order":      "\n## Rules that name it\n\nThe beginning of each; `norm context ID` gives the rule.\n\n- ORD-3. Orders close.\n\n",
		"order line": "- ORD-2. An order line has one item, and one two three four five six seven eight nine …\n",
	} {
		if out, err := runNorm(t, norm, goodDoc, goodTest, "context", name); err != nil || !strings.Contains(out, want) {
			t.Errorf("%s: err %v, out:\n%s", name, err, out)
		}
	}
	out, err := runNorm(t, norm, goodDoc, goodTest, "context", "ORD-2")
	if err != nil || !strings.HasSuffix(out, "ten.\n\n## Terms\n\n- Item: One product in it.\n- Order line: One row.\n") {
		t.Fatalf("err %v, out:\n%s", err, out)
	}
}

func TestContextNamesTheLikelyTermForAnotherWord(t *testing.T) {
	for word, want := range map[string]string{
		"Case":    `"Case" is banned, use "Order"`,
		"orders":  `unknown term "orders", perhaps Order`,
		"Odrer":   `unknown term "Odrer", perhaps Order`,
		"ite":     `unknown term "ite", perhaps Item`,
		"Basket":  `unknown term "Basket", perhaps Order`,
		"Invoice": `unknown term "Invoice"`,
	} {
		if _, err := runNorm(t, good, goodDoc, "", "context", word); err == nil || err.Error() != want {
			t.Errorf("want %s, got %v", want, err)
		}
	}
}

func gitIn(t *testing.T, root string, args ...string) {
	t.Helper()
	args = append([]string{"-C", root, "-c", "user.name=x", "-c", "user.email=x@x.test", "-c", "commit.gpgsign=false"}, args...)
	if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func write(t *testing.T, root, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCheckSinceSeesOnlyTheWordsOfChangedLines(t *testing.T) {
	old := append(slices.Clone(goodCode), symbol{file: "src/n.ts", descriptor: "oldCase().", line: 1}, symbol{file: "src/n.ts", descriptor: "f().", comment: "Closes a\ncase.", line: 20})
	root := project(t, good, goodDoc+"An old case.\nThe end.\n", goodTest, old)
	write(t, root, "src/n.ts", strings.Repeat("\n", 30))
	write(t, root, "docs/старый b.md", "An old case.\n")
	gitIn(t, root, "init", "-q", "-b", "main")
	gitIn(t, root, "add", ".")
	gitIn(t, root, "commit", "-qm", "old")
	gitIn(t, root, "switch", "-qc", "feature")

	check := func(want ...string) {
		t.Helper()
		writeIndex(t, filepath.Join(root, "code.scip"), old)
		out, err := runIn(root, "check", "-since", "main")
		if len(want) == 0 {
			if err != nil {
				t.Fatalf("err %v, out:\n%s", err, out)
			}
			return
		}
		if !errors.Is(err, errProblems) || out != strings.Join(want, "\n")+fmt.Sprintf("\n%d problems\n", len(want)) {
			t.Fatalf("err %v, want %q, out:\n%s", err, want, out)
		}
	}
	const use = `"case" is banned, use "Order"`

	check()
	if out, err := runIn(root, "check"); !errors.Is(err, errProblems) || !strings.HasSuffix(out, "4 problems\n") {
		t.Fatalf("without -since, old words count: err %v, out:\n%s", err, out)
	}

	// A line that looks like a diff header, a committed line, a file without a last line break, a
	// name with a space and a new file. The old case.md line 8 only moves to line 9.
	write(t, root, "docs/a.md", "++ b/docs/x.md case\n"+goodDoc+"An old case.\nThe end of a case.")
	gitIn(t, root, "commit", "-qam", "new")
	write(t, root, "docs/старый b.md", "An old case.\nA new case.\n")
	write(t, root, "docs/new.md", "A case.\n")
	check("docs/a.md:1: "+use, "docs/a.md:10: "+use, "docs/new.md:1: "+use, "docs/старый b.md:2: "+use)

	// Main moves on: its lines are not lines of the branch.
	gitIn(t, root, "stash", "-qu")
	gitIn(t, root, "switch", "-q", "main")
	write(t, root, "docs/старый b.md", "Main has no word.\n")
	gitIn(t, root, "commit", "-qam", "main")
	gitIn(t, root, "switch", "-q", "feature")
	check("docs/a.md:1: "+use, "docs/a.md:10: "+use)

	// In the code, a name counts by its line and a comment by the lines above the name.
	gitIn(t, root, "checkout", "-q", "main", "--", "docs/a.md")
	write(t, root, "src/n.ts", strings.Repeat("\n", 18)+"// case\n"+strings.Repeat("\n", 11))
	check("src/n.ts:21: comment of f: " + use)
	write(t, root, "src/n.ts", "\nchanged\n"+strings.Repeat("\n", 28))
	check("src/n.ts:2: name oldCase: " + use)
}

func TestCheckSinceReportsOtherProblemsOnOldLines(t *testing.T) {
	root := project(t, good, goodDoc+"See ORD-9.\n", goodTest, goodCode)
	gitIn(t, root, "init", "-q", "-b", "main")
	gitIn(t, root, "add", ".")
	gitIn(t, root, "commit", "-qm", "old")
	out, err := runIn(root, "check", "-since", "main")
	if !errors.Is(err, errProblems) || out != "docs/a.md:8: names unknown rule ORD-9\n1 problems\n" {
		t.Fatalf("err %v, out:\n%s", err, out)
	}
}

func TestCheckSinceFailsWithoutTheRevision(t *testing.T) {
	root := project(t, good, goodDoc, goodTest, goodCode)
	if _, err := runIn(root, "check", "-since", "main"); err == nil || errors.Is(err, errProblems) {
		t.Fatalf("no repository: got %v", err)
	}
	gitIn(t, root, "init", "-q", "-b", "main")
	gitIn(t, root, "add", ".")
	gitIn(t, root, "commit", "-qm", "old")
	if _, err := runIn(root, "check", "-since", "nowhere"); err == nil || errors.Is(err, errProblems) || !strings.Contains(err.Error(), "nowhere") {
		t.Fatalf("got %v", err)
	}
}

func TestCheckFindsBannedWordsInCode(t *testing.T) {
	for name, c := range map[string]struct {
		add  symbol
		want string
	}{
		"camel case name":  {symbol{descriptor: "openCaseID()."}, `src/n.ts:5: name openCaseID: "case" is banned, use "Order"`},
		"snake case name":  {symbol{descriptor: "max_cases."}, `src/n.ts:5: name max_cases: "case" is banned, use "Order"`},
		"after an acronym": {symbol{descriptor: "HTTPCase#"}, `src/n.ts:5: name HTTPCase: "case" is banned, use "Order"`},
		"member":           {symbol{descriptor: "Run#caseId."}, `src/n.ts:5: name Run.caseId: "case" is banned, use "Order"`},
		"key of a literal": {symbol{descriptor: "case0:"}, `src/n.ts:5: name case: "case" is banned, use "Order"`},
		"broken pattern":   {symbol{descriptor: "f().(`{\n\tcase,\n}`)"}, `src/n.ts:5: name f.{ case, }: "case" is banned, use "Order"`},
		"comment":          {symbol{descriptor: "f().", comment: "Closes a\ncase."}, `src/n.ts:5: comment of f: "case" is banned, use "Order"`},
	} {
		t.Run(name, func(t *testing.T) {
			c.add.file, c.add.line = "src/n.ts", 4
			root := project(t, good, goodDoc, goodTest, append(slices.Clone(goodCode), c.add))
			out, err := runIn(root, "check")
			if !errors.Is(err, errProblems) || out != c.want+"\n1 problems\n" {
				t.Fatalf("err %v, want %s, out:\n%s", err, c.want, out)
			}
		})
	}
}

// scip-go repeats the comment of a package in each of its files.
func TestCheckReportsARepeatedCommentOnce(t *testing.T) {
	root := project(t, good, goodDoc, goodTest, goodCode)
	info := &scip.SymbolInformation{Symbol: "scip-go gomod x 1 pkg/", Documentation: []string{"Opens a case."}}
	data, err := proto.Marshal(&scip.Index{Documents: []*scip.Document{
		{RelativePath: "src/a.ts", Symbols: []*scip.SymbolInformation{info}},
		{RelativePath: "src/b.ts", Symbols: []*scip.SymbolInformation{info}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.scip"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	norm := strings.Replace(good, "[code.scip]", "[code.scip, go.scip]", 1)
	if err := os.WriteFile(filepath.Join(root, "norm.yaml"), []byte(norm), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := runIn(root, "check")
	if !errors.Is(err, errProblems) || strings.Count(out, "\n") != 2 {
		t.Fatalf("err %v, out:\n%s", err, out)
	}
}

func TestCheckReportsCodeThatNoIndexCovers(t *testing.T) {
	norm := strings.Replace(good, "index: [code.scip]\n", "", 1)
	norm = strings.Replace(norm, "  - { word: case, in: \"src/old/*\", because: History. }\n", "", 1)
	out, err := runNorm(t, norm, goodDoc, goodTest, "check")
	if !errors.Is(err, errProblems) || !strings.HasPrefix(out, `term "Order": names code src/order.ts#Order, but the norm has no index`) {
		t.Fatalf("err %v, out:\n%s", err, out)
	}
}

func TestCheckRefusesAStaleIndex(t *testing.T) {
	for name, change := range map[string]func(file string) error{
		"changed file": func(file string) error {
			later := time.Now().Add(time.Hour)
			return os.Chtimes(file, later, later)
		},
		"removed file": os.Remove,
	} {
		t.Run(name, func(t *testing.T) {
			root := project(t, good, goodDoc, goodTest, goodCode)
			if err := change(filepath.Join(root, "src/a.ts")); err != nil {
				t.Fatal(err)
			}
			_, err := runIn(root, "check")
			if err == nil || errors.Is(err, errProblems) || !strings.Contains(err.Error(), "is stale") {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestTransitionsListEveryEventInEveryReachableState(t *testing.T) {
	out, err := runNorm(t, good, goodDoc, goodTest, "transitions", "order")
	want := `[
{"from":{"freeze":"off","status":"active"},"event":"close","to":{"freeze":"off","status":"closed"}},
{"from":{"freeze":"off","status":"active"},"event":"freeze","to":{"freeze":"on","status":"paused"}},
{"from":{"freeze":"off","status":"closed"},"event":"close","to":null},
{"from":{"freeze":"off","status":"closed"},"event":"freeze","to":{"freeze":"on","status":"closed"}},
{"from":{"freeze":"on","status":"paused"},"event":"close","to":{"freeze":"on","status":"closed"}},
{"from":{"freeze":"on","status":"paused"},"event":"freeze","to":{"freeze":"on","status":"paused"}},
{"from":{"freeze":"on","status":"closed"},"event":"close","to":null},
{"from":{"freeze":"on","status":"closed"},"event":"freeze","to":{"freeze":"on","status":"closed"}}
]`
	if err != nil || out != strings.ReplaceAll(want, "\n", "")+"\n" {
		t.Fatalf("err %v, out:\n%s", err, out)
	}
}

// A broken rule must not stop the replay: the table describes the code as it is.
func TestTransitionsWorkWhileARuleIsBroken(t *testing.T) {
	norm := strings.Replace(good, "Order: { freeze: \"on\", status: active }", "Order: { status: active }", 1)
	if out, err := runNorm(t, norm, goodDoc, goodTest, "transitions", "order"); err != nil || !strings.HasPrefix(out, "[{") {
		t.Fatalf("err %v, out:\n%s", err, out)
	}
}

func TestTransitionsRefuseAnUnusableLifecycle(t *testing.T) {
	for name, c := range map[string]struct{ norm, lifecycle, want string }{
		"unknown name":   {good, "Cart", `unknown term "Cart"`},
		"no lifecycle":   {good, "Item", `term "Item" has no lifecycle`},
		"mistyped value": {strings.Replace(good, "[active, paused]", "[active, pused]", 1), "Order", `"status" is never "pused"`},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := runNorm(t, c.norm, goodDoc, goodTest, "transitions", c.lifecycle)
			if err == nil || out != "" || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, out:\n%s", err, out)
			}
		})
	}
}

// Two ways lead to the broken state; the report shows the short one, whatever the order of the names.
func TestABrokenRuleComesWithAShortestPath(t *testing.T) {
	l := Lifecycle{
		Start: Condition{"n": {"0"}},
		Events: map[string][]Case{
			"a": {{When: Condition{"n": {"0"}}, Set: State{"n": "1"}}},
			"b": {{When: Condition{"n": {"1"}}, Set: State{"n": "2"}}},
			"c": {{When: Condition{"n": {"2"}}, Set: State{"n": "bad"}}},
			"z": {{When: Condition{"n": {"1"}}, Set: State{"n": "bad"}}},
		},
	}
	found, problems := l.check()
	if got := found.pathTo(Condition{"n": {"bad"}}); len(problems) != 0 || got != "(n: 0) → a → z → (n: bad)" {
		t.Fatalf("got %q, problems %q", got, problems)
	}
}

func TestTheNormCanIncludeTopics(t *testing.T) {
	head, rules, _ := strings.Cut(good, "rules:")
	root := project(t, "include: [\"parts/*.yaml\"]"+head, goodDoc, goodTest, goodCode)
	if err := os.Mkdir(filepath.Join(root, "parts"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, root, "parts/sales.yaml", "is: From the cart to the payment.\nrules:"+rules)
	write(t, root, "parts/carts.yaml", "is: Before the order.\nterms: { Cart: { is: A basket. } }")
	if out, err := runIn(root, "check"); err != nil || out != "ok: 3 terms, 1 rules, 0 untested\n" {
		t.Fatalf("err %v, out:\n%s", err, out)
	}

	for name, want := range map[string]string{
		"": "`norm context NAME` gives a topic, a term or a rule.\n" + `
## norm

Terms: Item, Order
Rules: 0

## carts

Before the order.

Terms: Cart
Rules: 0

## sales

From the cart to the payment.

Rules: 1
`,
		"Carts": "# carts\n\nBefore the order.\n\n## Terms\n\n- Cart: A basket.\n",
		"sales": "# sales\n\nFrom the cart to the payment.\n\n## Must hold\n\n" +
			"- ORD-1. While sales are frozen, no order is active. (never Order: freeze is on and status is active)\n",
	} {
		args := []string{"context"}
		if name != "" {
			args = append(args, name)
		}
		if out, err := runIn(root, args...); err != nil || out != want {
			t.Errorf("context %q: err %v, out:\n%s", name, err, out)
		}
	}

	for text, want := range map[string]string{
		"is: x\nterms: { Item: { is: Twin. } }":     `carts.yaml: "Item" is already in`,
		"is: x\nrules: { ORD-1: { text: Twin. } }":  `"ORD-1" is already in`,
		"is: x\ndocs: [x]":                          "carts.yaml",
		"is: x\nterms: { Cart: { is: } }":           "carts.yaml: terms → Cart → is has no value",
		"terms: { Cart: { is: A basket. } }":        "carts.yaml: no `is`",
		"is: x\nterms: { Carts: { is: Baskets. } }": `carts.yaml: the topic has the name of the term "Carts"`,
	} {
		write(t, root, "parts/carts.yaml", text)
		if _, err := runIn(root, "check"); err == nil || errors.Is(err, errProblems) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v", text, err)
		}
	}
}

func TestCheckReadsWhatATopicIs(t *testing.T) {
	root := project(t, "include: [parts.yaml]\n"+good, goodDoc, goodTest, goodCode)
	write(t, root, "parts.yaml", "is: The purchase flow.\nterms: { Cart: { is: A basket., banned: [purchase] } }")
	if out, err := runIn(root, "check"); !errors.Is(err, errProblems) || !strings.Contains(out, `topic "parts": "purchase" is banned, use "Cart"`) {
		t.Fatalf("err %v, out:\n%s", err, out)
	}
}

func TestATermCanHaveTheNameOfTheMainFile(t *testing.T) {
	norm := strings.Replace(good, "terms:", "terms:\n  Norm: { is: The agreed price. }", 1)
	if out, err := runNorm(t, norm, goodDoc, goodTest, "context", "norm"); err != nil || !strings.HasPrefix(out, "# Norm\n\nThe agreed price.") {
		t.Fatalf("err %v, out:\n%s", err, out)
	}
}

func TestATopicListsItsRulesByNumber(t *testing.T) {
	norm := good + "  ORD-10: { text: Ten. }\n  ORD-2: { text: Two. }\n  ORD-2.1: { text: Two and one. }\n"
	out, err := runNorm(t, norm, goodDoc, goodTest, "context", "norm")
	if err != nil {
		t.Fatal(err)
	}
	at := -1
	for _, id := range []string{"ORD-1. ", "ORD-2. ", "ORD-2.1. ", "ORD-10. "} {
		next := strings.Index(out, "- "+id)
		if next <= at {
			t.Fatalf("%s is out of order:\n%s", id, out)
		}
		at = next
	}
}

func TestCheckAcceptsANormWithoutRules(t *testing.T) {
	norm, _, _ := strings.Cut(good, "rules:")
	out, err := runNorm(t, norm, goodDoc, "// utf-8", "check")
	if !errors.Is(err, errProblems) || out != "tests \"**/*_test.go\": the mark finds no rule\n1 problems\n" {
		t.Fatalf("a mark without a rule: err %v, out:\n%s", err, out)
	}
	norm = strings.Replace(norm, ", mark: 'rules\\([^)]*\\)'", "", 1)
	out, err = runNorm(t, norm, goodDoc, "// utf-8", "check")
	if err != nil || out != "ok: 2 terms, 0 rules, 0 untested\n" {
		t.Fatalf("err %v, out:\n%s", err, out)
	}
}

func TestABannedPhraseDoesNotSpanTwoEvents(t *testing.T) {
	norm := strings.Replace(good, "[case, покупка]", "[case, покупка, close freeze]", 1)
	if out, err := runNorm(t, norm, goodDoc, goodTest, "check"); err != nil {
		t.Fatalf("err %v, out:\n%s", err, out)
	}
}

func TestATooLargeLifecycleIsAProblem(t *testing.T) {
	digits := Values{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9"}
	events := map[string][]Case{}
	start, one := Condition{}, Condition{}
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		start[name], one[name] = digits, Values{"0"}
		for _, d := range digits {
			events[name+d] = []Case{{Set: State{name: d}}}
		}
	}
	for want, l := range map[string]Lifecycle{
		"more than 10000 start states, make it smaller": {Start: start, Events: events},
		"more than 10000 states, make it smaller":       {Start: one, Events: events},
	} {
		if _, got := l.check(); len(got) != 1 || got[0] != want {
			t.Fatalf("want %q, got %q", want, got)
		}
	}
}
