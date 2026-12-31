package main

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/goccy/go-yaml"
)

const good = `
docs: ["docs/*.md"]
tests: [{ files: "**/*_test.go", mark: 'rules\([^)]*\)' }]
code: ["src/**/*.ts"]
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

// files are the texts of files by path.
type files map[string]string

var goodCode = files{
	"src/order.ts":   "// An order.\nexport class Order {\n\tclose() {}\n}\nnew Order()\n",
	"src/old/one.ts": "/** Opens a case. */\nexport function openCase() {}\n",
	"src/a.ts":       "import type { Order } from './order.ts'\nexport const a = { showcase: 1 as Order }\n",
	"src/b.ts":       "import * as orders from \"./order\"\nexport const b = [orders.Order, orders.Order]\n",
}

// with adds one file.
func (f files) with(name, text string) files {
	all := maps.Clone(f)
	all[name] = text

	return all
}

// project writes a project with one document and one test file.
func project(t *testing.T, norm, doc, test string, code files) string {
	t.Helper()
	root := t.TempDir()
	all := files{"norm.yaml": norm, "docs/a.md": doc, "pkg/a_test.go": test, "pkg/b_test.go": "// nothing"}
	maps.Copy(all, code)
	for name, body := range all {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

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
		"state with no way to an end": {old: "      events:\n", new: "      end: { status: closed }\n      events:\n        lose: [{ when: { status: paused }, set: { status: lost } }]\n", want: lifecycleProblem + `no way to an end from the last state of (freeze: off, status: active) → freeze → lose → (freeze: on, status: lost)`},
		"mistyped end":                {old: "      events:\n", new: "      end: { status: closd }\n      events:\n", want: lifecycleProblem + `end: "status" is never "closd"`},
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
		"rule of many words":          {old: "While sales are frozen", new: strings.Repeat("While sales are frozen ", 15), want: "rule ORD-1: 65 words, at most 60: split it"},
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
		"unknown key in a rule": {"    about:", "    abuot:", "abuot"},
		"code of no language":   {"src/**/*.ts", "docs/*.md", "code: docs/a.md: Norm reads only .go, .mts, .py, .ts, .tsx"},
		"removed key":           {"    banned:", "    starts: [active]\n    banned:", "starts"},
		"glob without a match":  {"docs/*.md", "doc/*.md", "matches no file"},
		"include of nothing":    {"docs:", "include: [\"parts/*.yaml\"]\ndocs:", "include: \"parts/*.yaml\" matches no file: write the topic, or add the line after it"},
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

Defined in: norm.yaml:9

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
- src/order.ts#Order.close

## Neighbors

- Item: One product in it.
`
	if err != nil || out != want {
		t.Fatalf("err %v, out:\n%s", err, out)
	}
}

func TestContextGivesARuleAndItsTerms(t *testing.T) {
	out, err := runNorm(t, good, goodDoc, goodTest, "context", "ord-1")
	want := `# ORD-1

While sales are frozen, no order is active. (never Order: freeze is on and status is active)

Defined in: norm.yaml:28

## Terms

- Item: One product in it.
- Order: What a customer buys.

## Tests

- pkg/a_test.go:2
`
	if err != nil || out != want {
		t.Fatalf("err %v, out:\n%s", err, out)
	}
}

func TestContextPrintsEachNameAndReportsTheUnknownOnes(t *testing.T) {
	rule, _ := runNorm(t, good, goodDoc, goodTest, "context", "ORD-1")
	term, _ := runNorm(t, good, goodDoc, goodTest, "context", "Item")
	out, err := runNorm(t, good, goodDoc, goodTest, "context", "ORD-1", "Invoice", "Item", "Case")
	if want := rule + "\n" + term; rule == "" || term == "" || out != want {
		t.Errorf("want:\n%s\ngot:\n%s", want, out)
	}
	want := "unknown term \"Invoice\"\n\"Case\" is banned, use \"Order\""
	if err == nil || err.Error() != want {
		t.Errorf("want %s, got %v", want, err)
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
	if err != nil || !strings.HasSuffix(out, "ten.\n\nDefined in: norm.yaml:34\n\n## Terms\n\n- Item: One product in it.\n- Order line: One row.\n") {
		t.Fatalf("err %v, out:\n%s", err, out)
	}
}

func TestContextNamesTheLikelyTermForAnotherWord(t *testing.T) {
	for word, want := range map[string]string{
		"Case":    `"Case" is banned, use "Order"`,
		"Odrer":   `unknown term "Odrer", perhaps Order`,
		"ite":     `unknown term "ite", perhaps Item`,
		"Invoice": `unknown term "Invoice"`,
	} {
		if _, err := runNorm(t, good, goodDoc, "", "context", word); err == nil || err.Error() != want {
			t.Errorf("want %s, got %v", want, err)
		}
	}
}

func TestContextOfAFilePutsItsOwnTestsFirst(t *testing.T) {
	const long = "Orders one two three four five six seven eight nine ten eleven twelve thirteen fourteen fifteen sixteen."
	norm := strings.Replace(good, "tests: [", "tests: [{ files: \"src/**/*.test.ts\", mark: '\\[.*\\]' }, ", 1) + "  ORD-2: Orders close.\n"
	marks, ids := "", []string{}
	for i := range 200 {
		id := fmt.Sprintf("ORD-%d", i+3)
		norm, marks, ids = norm+"  "+id+": "+long+"\n", marks+"test('["+id+"]')\n", append(ids, id)
	}
	// The own test does not import the file.
	code := goodCode.with("src/a.test.ts", "test('[ORD-2]')\n").with("src/all.test.ts", "import { a } from './a'\nf(a)\ntest('[ORD-2]')\n"+marks)
	want := "# src/a.ts\n\n## Terms that it uses\n\n- Order: What a customer buys.\n\n`norm context TERM` gives the rules of a term.\n\n## Rules of its own tests\n\n- ORD-2. Orders close.\n\n## Rules of other tests that use it\n\n" +
		"Too many to show; `norm context ID` gives a rule.\n\n" + strings.Join(ids, ", ") + "\n"
	if out, err := runIn(project(t, norm, goodDoc, goodTest, code), "context", "src/a.ts"); err != nil || out != want {
		t.Errorf("err %v, out:\n%s", err, out)
	}
}

func TestOwnTest(t *testing.T) {
	for test, file := range map[string]string{
		"a/close.test.ts": "a/close.ts", "a/view.spec.tsx": "a/view.tsx", "a/close_test.go": "a/close.go", "a/test_close.py": "a/close.py",
	} {
		if !ownTest(test, file) || ownTest(test, "b/"+path.Base(file)) || ownTest(test, "a/other.ts") || ownTest(file, "a/close.js") {
			t.Errorf("%s, %s", test, file)
		}
	}
}

func TestContextBoundsALongListOfRules(t *testing.T) {
	const long = "Orders one two three four five six seven eight nine ten eleven twelve thirteen fourteen fifteen sixteen."
	const short = "- ORD-2. Orders one two three four five six seven eight nine ten eleven twelve thirteen fourteen fifteen …\n"
	const hint = "norm context ID"
	some, many := good, good
	for i := range 300 {
		rule := fmt.Sprintf("  ORD-%d: %s\n", i+2, long)
		if i < 50 {
			some += rule
		}
		many += rule
	}
	for _, c := range []struct{ norm, name, want, not string }{
		{some, "norm", "- ORD-2. " + long + "\n", hint},
		{many, "norm", hint, long},
		{some, "Order", short, "too many"},
		{many, "Order", "\n300, too many to list. Add a word: `norm context \"Order WORD\"`.\n", short},
		{many, "Order sixteen", short, long},
	} {
		out, err := runNorm(t, c.norm, goodDoc, goodTest, "context", c.name)
		if err != nil || !strings.Contains(out, c.want) || strings.Contains(out, c.not) {
			t.Errorf("%d rules, %s: err %v, out:\n%.600s", strings.Count(c.norm, "ORD-"), c.name, err, out)
		}
	}
}

func TestContextSearchesAnotherWord(t *testing.T) {
	norm := good + "  ORD-2: A paid order ships.\n  ORD-3: Links to a parcel stay.\n"
	const head = "\n\nNo topic, term, rule or file has this name. These contain it.\n"
	const order, two = "- Order: What a customer buys.\n", "- ORD-2. A paid order ships.\n"
	const one = "- ORD-1. While sales are frozen, no order is active. (never Order: freeze is on and status is active)\n"
	for query, want := range map[string]string{
		"orders":       "\n## Terms\n\n" + order + "\n## Rules\n\n" + one + two,
		"Basket":       "\n## Terms\n\n" + order,
		"link":         "\n## Rules\n\n- ORD-3. Links to a parcel stay.\n",
		"ships orders": "\n## Rules\n\n" + two,
	} {
		out, err := runNorm(t, norm, goodDoc, goodTest, "context", query)
		if want = "# Search: " + query + head + want; err != nil || out != want {
			t.Errorf("err %v, want:\n%s\ngot:\n%s", err, want, out)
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
	const old = "\nconst oldCase = 1\n\n// Closes a\n// case.\nfunction f() {}\n"
	root := project(t, good, goodDoc+"An old case.\nThe end.\n", goodTest, goodCode.with("src/n.ts", old))
	write(t, root, "docs/старый b.md", "An old case.\n")
	gitIn(t, root, "init", "-q", "-b", "main")
	gitIn(t, root, "add", ".")
	gitIn(t, root, "commit", "-qm", "old")
	gitIn(t, root, "switch", "-qc", "feature")

	check := func(want ...string) {
		t.Helper()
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

	// In the code, a name and a comment count by their own lines.
	gitIn(t, root, "checkout", "-q", "main", "--", "docs/a.md")
	write(t, root, "src/n.ts", strings.Replace(old, "Closes a", "Shuts a", 1))
	check("src/n.ts:4: comment of f: " + use)
	write(t, root, "src/n.ts", strings.Replace(old, "= 1", "= 2", 1))
	check("src/n.ts:2: name oldCase: " + use)
	write(t, root, "src/n.ts", strings.Replace(old, "f() {}", "f() { return 1 }", 1))
	check()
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
	const use = `"case" is banned, use "Order"`
	for name, c := range map[string]struct{ code, want string }{
		"camel case name":  {"\nlet openCaseID", "2: name openCaseID"},
		"snake case name":  {"let max_cases", "1: name max_cases"},
		"after an acronym": {"class HTTPCase {}", "1: name HTTPCase"},
		"member":           {"interface Run {\n\tcaseId: string\n}", "2: name Run.caseId"},
		"key of a literal": {"const run = {\n\tcase: 1,\n}", "2: name run.case"},
		"comment":          {"/**\n * Closes a\n * case.\n */\nexport default function f() {}", "1: comment of f"},
	} {
		t.Run(name, func(t *testing.T) {
			root := project(t, good, goodDoc, goodTest, goodCode.with("src/n.ts", c.code))
			out, err := runIn(root, "check")
			if want := "src/n.ts:" + c.want + ": " + use + "\n1 problems\n"; !errors.Is(err, errProblems) || out != want {
				t.Fatalf("err %v, want %s, out:\n%s", err, want, out)
			}
		})
	}
}

func TestCheckIgnoresTheInsideOfAFunction(t *testing.T) {
	const code = "export const f = (caseId: string) => {\n\t// case\n\tconst theCase = { case: caseId }\n}\n// case\n\nlet x = 1; // case\nlet y;\n"
	root := project(t, good, goodDoc, goodTest, goodCode.with("src/n.ts", code))
	if out, err := runIn(root, "check"); err != nil {
		t.Fatalf("err %v, out:\n%s", err, out)
	}
}

func TestCheckReportsCodeWithoutGlobs(t *testing.T) {
	norm := strings.Replace(good, "code: [\"src/**/*.ts\"]\n", "", 1)
	norm = strings.Replace(norm, "  - { word: case, in: \"src/old/*\", because: History. }\n", "", 1)
	out, err := runNorm(t, norm, goodDoc, goodTest, "check")
	if !errors.Is(err, errProblems) || !strings.HasPrefix(out, "term \"Order\": names code src/order.ts#Order, but the norm has no `code`") {
		t.Fatalf("err %v, out:\n%s", err, out)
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

func TestChartDrawsTheReachableStates(t *testing.T) {
	norm := strings.Replace(good, "      events:\n", "      end: { status: closed }\n      events:\n", 1)
	out, err := runNorm(t, norm, goodDoc, goodTest, "chart", "order")
	want := `stateDiagram-v2
    state "freeze: off, status: active" as s0
    state "freeze: off, status: closed" as s1
    state "freeze: on, status: paused" as s2
    state "freeze: on, status: closed" as s3
    [*] --> s0
    s0 --> s1: close
    s0 --> s2: freeze
    s1 --> s3: freeze
    s2 --> s3: close
    s1 --> [*]
    s3 --> [*]
`
	if err != nil || out != want {
		t.Fatalf("err %v, out:\n%s", err, out)
	}
	if out, err := runNorm(t, norm, goodDoc, goodTest, "check"); err != nil {
		t.Fatalf("a lifecycle where each state has a way to an end: err %v, out:\n%s", err, out)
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

	if out, err := runIn(root, "context", "ORD-1"); err != nil || !strings.Contains(out, "\nDefined in: parts/sales.yaml:3\n") {
		t.Errorf("err %v, out:\n%s", err, out)
	}

	for name, want := range map[string]string{
		"": "`norm context NAME` gives a topic, a term, a rule, or a file or folder of the project.\n" + `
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
		"Carts": "# carts\n\nDefined in: parts/carts.yaml\n\nBefore the order.\n\n## Terms\n\n- Cart: A basket.\n",
		"sales": "# sales\n\nDefined in: parts/sales.yaml\n\nFrom the cart to the payment.\n\n## Must hold\n\n" +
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

func TestARuleCanBeOnlyItsText(t *testing.T) {
	norm := good + "  ORD-2: Orders close.\n"
	out, err := runNorm(t, norm, goodDoc, goodTest, "context", "ORD-2")
	if err != nil || out != "# ORD-2\n\nOrders close.\n\nDefined in: norm.yaml:32\n\n## Terms\n\n- Order: What a customer buys.\n" {
		t.Fatalf("err %v, out:\n%s", err, out)
	}
}

func TestContextOfAPathGivesTheRulesOfItsTests(t *testing.T) {
	norm := strings.Replace(good, "tests: [", "tests: [{ files: \"src/**/*.test.ts\", mark: '\\[.*\\]' }, ", 1) + "  ORD-2: Orders close.\n  ORD-3: Orders open.\n  ORD-4: Orders wait.\n"
	code := goodCode.
		with("src/shop/close.test.ts", "import { Order } from '../order.js'\n// ORD-3\ntest('[ORD-2]')\n").
		with("src/shop/open.test.ts", "test('[ORD-3]')\n").
		with("src/index.ts", "export * from './a'\n").
		with("src/shop/a.test.ts", "import { a } from '..'\nf(a)\ntest('[ORD-4]')\n").
		with("src/shop/late.test.ts", "const late = await import('../late.ts')\ntest('[ORD-4]')\n").
		with("src/late.ts", "export const late = 1\n").
		with("src/lone.ts", "export const lone = 1\n")
	root := project(t, norm, goodDoc, goodTest, code)
	const two, three, four = "- ORD-2. Orders close.\n", "- ORD-3. Orders open.\n", "- ORD-4. Orders wait.\n"
	const own, other = "\n## Rules of its own tests\n\n", "\n## Rules of other tests that use it\n\n"
	const uses = "\n## Terms that it uses\n\n- Order: What a customer buys.\n\n`norm context TERM` gives the rules of a term.\n"
	for place, want := range map[string]string{
		"src/order.ts":            "# src/order.ts\n\n## Terms\n\n- Order: What a customer buys.\n" + other + two,
		"./src/shop/":             "# src/shop\n" + own + two + three + four,
		"src/shop/open.test.ts":   "# src/shop/open.test.ts\n" + own + three,
		"src/a.ts":                "# src/a.ts\n" + uses + other + four,
		"src/late.ts":             "# src/late.ts\n" + other + four,
		"src/b.ts":                "# src/b.ts\n" + uses,
		"src/lone.ts":             "# src/lone.ts\n\nNo term names its code or the code that it uses, and no test of it names a rule.\n",
		filepath.Join("pkg", "."): "# pkg\n" + own + "- ORD-1. While sales are frozen, no order is active. (never Order: freeze is on and status is active)\n",
	} {
		if out, err := runIn(root, "context", place); err != nil || out != want {
			t.Errorf("%s: err %v, want:\n%s\nout:\n%s", place, err, want, out)
		}
	}
	if _, err := runIn(root, "context", "src/none.ts"); err == nil || !strings.Contains(err.Error(), "unknown term") {
		t.Fatalf("got %v", err)
	}
}

// indexOf builds the index of files that are all code.
func indexOf(t *testing.T, all files) *Index {
	t.Helper()
	project := fstest.MapFS{}
	globs := []string{}
	for name, text := range all {
		project[name] = &fstest.MapFile{Data: []byte(text)}
		if languages[filepath.Ext(name)] != nil {
			globs = append(globs, name)
		}
	}
	index, err := BuildIndex(Norm{Code: globs}, project)
	if err != nil {
		t.Fatal(err)
	}

	return index
}

func TestIndexFindsTheDefinitionsOfALanguage(t *testing.T) {
	for file, c := range map[string]struct {
		code string
		want []string
	}{
		"a.go": {`// Package a.
package a

// Max is big.
const Max, min = 1, 2

type (
	// Order is one.
	Order[T any] struct {
		// ID names it.
		ID, Key string
		Of      struct{ Deep int }
	}
	Closer interface{ Close(why string) error }
)

// Close ends it.
func (o *Order[T]) Close() { type local struct{} }

// Kinds.
const (
	// A is one.
	A = 1
	B = 2
)

type Big struct{ *Order[int]; sync.Mutex }

func Open(order int) { x := 1; _ = x }
`, []string{
			"5 Max: Max is big.", "5 min: Max is big.", "9 Order: Order is one.", "11 Order.ID: ID names it.", "11 Order.Key: ID names it.",
			"12 Order.Of:", "12 Order.Of.Deep:", "14 Closer:", "14 Closer.Close:", "18 Order.Close: Close ends it.",
			"23 A: A is one. + Kinds.", "24 B:", "27 Big:", "27 Big.Order:", "27 Big.Mutex:", "29 Open:",
		}},
		"a.py": {`# The limit.
LIMIT: int = 1
low, high = 1, 2
first = second = 1

@dataclass
class Order:
    """What one
    customer buys."""

    # Its name.
    name: str

    def __init__(self, key):
        self.key = key
        self.key, self.other = 2, 3
        local = 1

    # Ends it.
    @property
    def close(self):
        pass
`, []string{
			"2 LIMIT: The limit.", "3 low:", "3 high:", "4 first:", "4 second:", "7 Order: What one customer buys.", "12 Order.name: Its name.",
			"14 Order.__init__:", "15 Order.key:", "16 Order.other:", "21 Order.close: Ends it.",
		}},
		"a.tsx": {`// The limit.
export const LIMIT = 1, other = 2
export const { a, b: [c], d = 1, ...rest } = load()
/** What one
 * customer buys. */
export default abstract class Order {
	// Its name.
	name = "x"
	#secret = (local: string) => { const inner = 1 }
	close(why: string): void { function inside() {} }
	constructor(private readonly repo: { url: string }, plain: string) {}
}
type Shape = { kind: "x"; "two words": { deep: string } }
enum Color { Red, Blue = 2 }
namespace Space { export const inside = 1 }
export const View = () => <div title="x">{[1].map((n) => ({ key: n }))}</div>
`, []string{
			"2 LIMIT: The limit.", "2 other:", "3 a:", "3 c:", "3 d:", "3 rest:", "6 Order: What one customer buys.", "8 Order.name: Its name.",
			"9 Order.#secret:", "10 Order.close:", "11 Order.constructor:", "11 Order.repo:", "13 Shape:", "13 Shape.kind:", "13 Shape.two words:", "13 Shape.two words.deep:",
			"14 Color:", "14 Color.Red:", "14 Color.Blue:", "15 Space:", "15 Space.inside:", "16 View:",
		}},
	} {
		t.Run(file, func(t *testing.T) {
			var got []string
			for _, s := range indexOf(t, files{file: c.code}).Symbols {
				var comments []string
				for _, c := range s.Comments {
					comments = append(comments, strings.Join(strings.Fields(strings.ReplaceAll(c.Text, `"""`, "")), " "))
				}
				comment := strings.Join(comments, " + ")
				got = append(got, strings.TrimSpace(fmt.Sprintf("%d %s: %s", s.Line, s.Name, comment)))
			}
			if !slices.Equal(got, c.want) {
				t.Fatalf("want:\n%s\ngot:\n%s", strings.Join(c.want, "\n"), strings.Join(got, "\n"))
			}
		})
	}
}

func TestIndexFollowsImports(t *testing.T) {
	index := indexOf(t, files{
		"web/tsconfig.json":     "{ \"extends\": \"./config/base\" }",
		"web/config/base.json":  "{ // a comment\n \"compilerOptions\": { \"paths\": { \"@/*\": [\"../src/*\"], \"@/old/*\": [\"../src/none/*\"], \"@/old/order\": [\"../src/order\"], }, }, }",
		"web/src/none/order.ts": "export class Order {}",
		"web/src/exact.ts":      "import { Order } from '@/old/order'\nlet x: Order",
		"web/src/pass.ts":       "import { Order } from './order'\nexport { Order }",
		"web/src/passed.ts":     "import { Order } from './pass'\nlet x: Order",
		"web/src/space.ts":      "export * as shop from './order'",
		"web/src/spaced.ts":     "import { shop } from './space'\nnew shop.Order()",
		"based/tsconfig.json":   "{ \"extends\": [\"./base.json\"] }",
		"based/base.json":       "{ \"compilerOptions\": { \"baseUrl\": \"src\" } }",
		"based/src/lib/a.ts":    "export const based = 1",
		"based/src/b.ts":        "import { based } from 'lib/a'\nf(based)",
		"index.ts":              "export const root = 1",
		"root.ts":               "import { root } from '.'\nf(root)",
		"web/src/order.ts":      "export class Order {}\nexport default function make() {}\nconst own = 1\nexport { own as shared }",
		"web/src/index.ts":      "export * from './order.ts'\nexport { Order as Bought } from './order'",
		"web/src/named.ts":      "import { type Order as O } from './order.js'\nlet x: O, y: O",
		"web/src/alias.ts":      "import make, * as all from '@/order'\nmake(all.Order)",
		"web/src/barrel.ts":     "import { Order, Bought, shared } from '.'\nf(Order, Bought, shared)",
		"web/src/stranger.ts":   "import { Order } from 'orders'\nlet x: Order",

		"go.mod":                "module x.test/shop // the shop\n",
		"order/order.go":        "package order\ntype Order struct{}\nfunc helper() {}",
		"order/same.go":         "package order\nvar o Order\nfunc f(Helper int) { _ = Helper }",
		"order/export_test.go":  "package order\nvar Helper = helper",
		"order/outside_test.go": "package order_test\nimport \"x.test/shop/order\"\nvar o = order.Helper",
		"cmd/main.go":           "package main\nimport o \"x.test/shop/order\"\nvar x o.Order\nvar y o.Order",
		"dot/main.go":           "package main\nimport . \"x.test/shop/order\"\nvar x Order",
		"cmd/stranger.go":       "package main\nimport \"y.test/shop/order\"\nvar z order.Order",

		"py/src/shop/__init__.py": "from .order import Order",
		"py/src/shop/order.py":    "class Order: pass",
		"py/src/shop/near.py":     "from . import order\nx = order.Order",
		"py/tests/test_order.py":  "from shop.order import Order as O\nO()",
		"py/tests/test_star.py":   "from shop.order import *\nprint(f'{Order}')",
		"py/tests/test_shop.py":   "import shop\nfrom shop import Order\nshop.Order(Order)",
		// Two modules that import each other whole.
		"py/src/ring/coin.py":  "from . import purse\nclass Coin: pass",
		"py/src/ring/purse.py": "from . import coin\nx = coin.Coin",
	})
	for ref, want := range map[string]map[string]int{
		"web/src/order.ts#Order":      {"web/src/named.ts": 2, "web/src/alias.ts": 1, "web/src/barrel.ts": 2, "web/src/exact.ts": 1, "web/src/passed.ts": 1, "web/src/spaced.ts": 1},
		"based/src/lib/a.ts#based":    {"based/src/b.ts": 1},
		"index.ts#root":               {"root.ts": 1},
		"web/src/order.ts#make":       {"web/src/alias.ts": 1},
		"web/src/order.ts#own":        {"web/src/barrel.ts": 1},
		"order/order.go#Order":        {"order/same.go": 1, "cmd/main.go": 2, "dot/main.go": 1},
		"order/order.go#helper":       {"order/export_test.go": 1},
		"order/export_test.go#Helper": {"order/outside_test.go": 1},
		"py/src/ring/coin.py#Coin":    {"py/src/ring/purse.py": 1},
		"py/src/shop/order.py#Order":  {"py/src/shop/near.py": 1, "py/tests/test_order.py": 1, "py/tests/test_shop.py": 2, "py/tests/test_star.py": 1},
	} {
		if len(index.Find(ref)) != 1 {
			t.Errorf("%s: found %d times", ref, len(index.Find(ref)))
		}
		file, name, _ := strings.Cut(ref, "#")
		if got := index.UsedIn(file, name); !maps.Equal(got, want) {
			t.Errorf("%s: want %v, got %v", ref, want, got)
		}
	}
}

func TestAPathOfMethodsHasTheTestsOfTheirType(t *testing.T) {
	index := indexOf(t, files{
		"go.mod":         "module x.test/shop\n",
		"order/order.go": "package order\ntype Order struct{}",
		"order/close.go": "package order\nfunc (o Order) Close() {}",
		"test/a_test.go": "package test\nimport \"x.test/shop/order\"\nvar o order.Order",
	})
	if users := index.UsersOf("order/close.go"); !users["test/a_test.go"] {
		t.Fatalf("got %v", users)
	}
}

func TestCheckSincePrintsTheRulesOfTheChangedFiles(t *testing.T) {
	root := project(t, good, goodDoc, goodTest, goodCode)
	gitIn(t, root, "init", "-q", "-b", "main")
	gitIn(t, root, "add", ".")
	gitIn(t, root, "commit", "-qm", "old")
	if out, err := runIn(root, "check", "-since", "main"); err != nil || out != "ok: 2 terms, 1 rules, 0 untested\n" {
		t.Fatalf("no file changed: err %v, out:\n%s", err, out)
	}

	write(t, root, "docs/b.md", "A note.\n")
	write(t, root, "pkg/a.go", "package pkg\n")
	out, err := runIn(root, "check", "-since", "main")
	want := "The changed files have tests of these rules. Does the change keep each rule?\n" +
		"- ORD-1. While sales are frozen, no order is active. (never Order: freeze is on and status is active)\n" +
		"ok: 2 terms, 1 rules, 0 untested\n"
	if err != nil || out != want {
		t.Fatalf("a file beside the test of ORD-1 changed: err %v, out:\n%s", err, out)
	}
	if out, err := runIn(root, "check"); err != nil || out != "ok: 2 terms, 1 rules, 0 untested\n" {
		t.Fatalf("without -since: err %v, out:\n%s", err, out)
	}
}

func TestDraftProposesARuleForEachTestAndATermThatATestAndOtherCodeUse(t *testing.T) {
	project := fstest.MapFS{
		"src/orderLine/line.ts":                {Data: []byte("export class OrderLine {}\nexport class Unused {}\nexport class FakeLine {}\nexport const MAX_LINES = 3\n")},
		"src/shop.ts":                          {Data: []byte("import { OrderLine, Unused } from './orderLine/line'\nf(OrderLine, Unused)\n")},
		"src/shop.test.ts":                     {Data: []byte("it('is in another folder', () => {})\n")},
		"src/orderLine/line.test.ts":           {Data: []byte("import { OrderLine } from './line'\ndescribe('OrderLine', () => {\n  it('keeps its price', () => { new OrderLine(new FakeLine()) })\n  it('should return correct price', () => {})\n  it('should return correct count', () => {})\n  it('should return correct tax and more', () => {})\n  it('should return correct', () => {})\n  it.each([1, 2])(`refuses a count of\n    zero`, () => {})\n})\ntest.skip('stands alone', () => {})\n")},
		"src/orderLine/line_test.go":           {Data: []byte("package line\n\nfunc TestLineKeepsItsOrder(t *testing.T) {}\n\nfunc helper() {}\n")},
		"src/orderLine/test_line.py":           {Data: []byte("def test_line_has_a_price():\n    pass\n\nclass TestLineTax:\n    def test_rounds_to_2_digits(self):\n        pass\n")},
		"src/orderLine/node_modules/x.test.ts": {Data: []byte("it('is not ours', () => {})\n")},
	}
	got, err := Draft(Norm{}, project, "src/orderLine")
	if err != nil {
		t.Fatal(err)
	}
	want := `# A draft from the tests under src/orderLine. Nothing in it is checked.
# Join the lines that state one rule, write the rule in the words of the product, and give it your own number.
# ` + "`norm tag ID FILE:LINE…`" + ` puts the ID into the names of its tests. A test that states no rule needs no ID.
is: ""
terms:
  Order Line:
    is: ""
    code: ["src/orderLine/line.ts#OrderLine"]
rules:
  # src/orderLine/line.test.ts
  OL-1: "OrderLine: keeps its price" # line 3
  OL-2: "OrderLine: should return correct …" # 3 tests, lines 4 to 6
  #   … price (line 4); count (line 5); tax and more (line 6)
  OL-3: "OrderLine: should return correct" # line 7
  OL-4: "OrderLine: refuses a count of zero" # line 8
  OL-5: "stands alone" # line 11
  # src/orderLine/line_test.go
  OL-6: "Line Keeps Its Order" # line 3
  # src/orderLine/test_line.py
  OL-7: "line has a price" # line 1
  OL-8: "Line Tax: rounds to 2 digits" # line 5
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}

	var norm Norm
	if err := yaml.Unmarshal([]byte(got), &norm); err != nil || len(norm.Rules) != 8 || len(norm.Terms) != 1 {
		t.Errorf("the draft is no topic: %v, %d rules, %d terms", err, len(norm.Rules), len(norm.Terms))
	}

	has := Norm{Terms: map[string]Term{"Order line": {Code: []string{"src/orderLine/line.ts#OrderLine"}}}, Rules: map[string]Rule{"OL-1": {}, "OL-4.2": {}, "OLD-9": {}}}
	project["src/orderLine/line.test.ts"] = &fstest.MapFile{Data: []byte("it('keeps its price [OL-1]', () => {})\nit('is new', () => {})\n")}
	got, err = Draft(has, project, "src/orderLine")
	if err != nil || strings.Contains(got, "terms:") || strings.Contains(got, "keeps its price") || !strings.Contains(got, `OL-5: "is new" # line 2`) {
		t.Errorf("err %v, with a norm:\n%s", err, got)
	}

	if _, err := Draft(Norm{}, project, "docs"); err == nil {
		t.Error("a folder without tests gave a draft")
	}
}

func TestTagPutsTheIDOfARuleIntoTheNamesOfTests(t *testing.T) {
	norm := strings.Replace(good, "tests: [", "tests: [{ files: \"src/**/*.test.ts\" }, ", 1) + "  ORD-2: Orders close.\n  ORD-21: Orders open.\n"
	test := "describe('Order', () => {\n  it('closes', () => {})\n  it(`opens\n    late [ORD-21]`, () => {})\n  it.each([1])(\"waits [ORD-2]\", () => {})\n  it(name, () => {})\n})\n"
	root := project(t, norm, goodDoc, goodTest, goodCode.with("src/a.test.ts", test).
		with("src/b_test.go", "package b\n\nfunc TestB(t *testing.T) {}\n").
		with("src/test_c.py", "class TestC:\n    def test_c(self):  # slow\n        pass\n\n    def test_d(self):\n        pass\n"))
	out, err := runIn(root, "tag", "ORD-2", "src/a.test.ts:2", "src/a.test.ts:3", "./src/a.test.ts:5", "src/a.test.ts:2")
	if err != nil || out != "ORD-2 is new in the names of 2 tests\n" {
		t.Fatalf("err %v, out %s", err, out)
	}
	want := "describe('Order', () => {\n  it('closes [ORD-2]', () => {})\n  it(`opens\n    late [ORD-21] [ORD-2]`, () => {})\n  it.each([1])(\"waits [ORD-2]\", () => {})\n  it(name, () => {})\n})\n"
	if got, _ := os.ReadFile(filepath.Join(root, "src/a.test.ts")); string(got) != want {
		t.Errorf("got:\n%s", got)
	}
	// The name of a Go or Python test is the name of a function: the ID goes into a comment after it.
	for range 2 {
		if _, err := runIn(root, "tag", "ORD-2", "src/b_test.go:3", "src/test_c.py:2", "src/test_c.py:5"); err != nil {
			t.Fatal(err)
		}
	}
	for file, want := range map[string]string{
		"src/b_test.go": "package b\n\nfunc TestB(t *testing.T) {} // [ORD-2]\n",
		"src/test_c.py": "class TestC:\n    def test_c(self):  # slow [ORD-2]\n        pass\n\n    def test_d(self):  # [ORD-2]\n        pass\n",
	} {
		if got, _ := os.ReadFile(filepath.Join(root, file)); string(got) != want {
			t.Errorf("%s: got:\n%s", file, got)
		}
	}
	// A norm that has only its settings does not stop the draft.
	if err := os.WriteFile(filepath.Join(root, "bare.yaml"), []byte("docs: [\"docs/*.md\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := runIn(root, "draft", "-norm", filepath.Join(root, "bare.yaml"), "src"); err != nil || !strings.Contains(out, "b_test.go") {
		t.Errorf("draft with a norm without terms: %v\n%s", err, out)
	}
	if out, err := runIn(root, "draft", "src"); err != nil || strings.Contains(out, "b_test.go") || strings.Contains(out, "test_c.py") {
		t.Errorf("the draft has the tests that name a rule: %v\n%s", err, out)
	}
	if out, err := runIn(root, "check"); err != nil {
		t.Errorf("check after tag: %v\n%s", err, out)
	}
	for _, c := range [][]string{
		{"ORD-9", "src/a.test.ts:2", "unknown rule ORD-9"},
		{"ORD-2", "src/a.test.ts:1", "no test starts on this line"},
		{"ORD-2", "src/a.test.ts:6", "no test starts on this line"},
		{"ORD-2", "src/a.test.ts", "want a test file and a line"},
	} {
		if _, err := runIn(root, "tag", c[0], c[1]); err == nil || !strings.Contains(err.Error(), c[2]) {
			t.Errorf("%v: got %v", c, err)
		}
	}
}

func TestCheckReportsARuleThatOnlyATestThatDoesNotRunNames(t *testing.T) {
	norm := strings.Replace(good, "tests: [", "tests: [{ files: \"src/**/*.test.ts\" }, ", 1) + "  ORD-2: Orders close.\n  ORD-3: Orders open.\n  ORD-4: Orders wait.\n  ORD-5: Orders end.\n"
	test := "it.skip('closes [ORD-2]', () => {})\ndescribe.skip('Order', () => {\n  it(`opens\n    [ORD-3]`, () => {})\n})\nxit('waits [ORD-4]', () => {})\nit.todo('ends [ORD-5]')\nit('waits and ends [ORD-4]', () => {})\n"
	out, err := runIn(project(t, norm, goodDoc, goodTest, goodCode.with("src/a.test.ts", test)), "check")
	want := "rule ORD-2: only a test that does not run names it, at src/a.test.ts:1\n" +
		"rule ORD-3: only a test that does not run names it, at src/a.test.ts:4\n" +
		"rule ORD-5: only a test that does not run names it, at src/a.test.ts:7\n3 problems\n"
	if !errors.Is(err, errProblems) || out != want {
		t.Errorf("err %v, out:\n%s", err, out)
	}
}

func TestDraftListsTheCodeThatOtherCodeUsesAndNoTestCalls(t *testing.T) {
	project := fstest.MapFS{
		"src/cart/cart.ts": {Data: []byte("export class Cart {\n  constructor() {}\n  add() {}\n  total() {}\n  private sum() {}\n  clear = () => {}\n}\n" +
			"export function open() {}\nexport const close = () => {}\nexport function tested() {}\nfunction own() {}\nexport class Fake {\n  add() {}\n}\n")},
		"src/cart/cart.test.ts":  {Data: []byte("import { Cart, Fake, tested } from './cart'\nit('adds [CAR-1]', () => { new Cart().add(new Fake()); tested() })\n")},
		"src/cart/bag.ts":        {Data: []byte("export class Bag {\n  add() {}\n}\n")},
		"src/shop.ts":            {Data: []byte("import { Cart, open, close, tested } from './cart/cart'\nimport { Bag } from './cart/bag'\nf(Cart, open, close, tested, Bag)\n")},
		"src/shop.test.ts":       {Data: []byte("import { Cart } from './cart/cart'\nit('clears', () => { new Cart().clear() })\n")},
		"src/cart/stock.go":      {Data: []byte("package cart\n\ntype Stock struct{}\n\nfunc (s Stock) Take() {}\nfunc (s Stock) put() {}\nfunc Fill() { Stock{}.Take() }\n")},
		"src/cart/use.go":        {Data: []byte("package cart\n\nfunc Use() { Fill(); _ = Stock{} }\n")},
		"src/cart/stock_test.go": {Data: []byte("package cart\n\nfunc TestFill(t *testing.T) { Fill() }\n")},
	}
	norm := Norm{Terms: map[string]Term{"Cart": {Code: []string{"src/cart/cart.ts#Cart"}}, "Stock": {Code: []string{"src/cart/stock.go#Stock"}}}, Rules: map[string]Rule{"CAR-1": {}}}
	got, err := Draft(norm, project, "src/cart")
	want := `# A draft from the tests under src/cart. Nothing in it is checked.
# It leaves out the tests that name a rule of the norm, and the code of its terms.
# Join the lines that state one rule, write the rule in the words of the product, and give it your own number.
# ` + "`norm tag ID FILE:LINE…`" + ` puts the ID into the names of its tests. A test that states no rule needs no ID.
rules:
  # src/cart/stock_test.go
  CAR-2: "Fill" # line 3
# No test calls these. Another function that a test calls can still run them.
#   src/cart/bag.ts:2 Bag.add
#   src/cart/cart.ts:4 Cart.total
#   src/cart/cart.ts:8 open
#   src/cart/cart.ts:9 close
#   src/cart/stock.go:5 Stock.Take
`
	if err != nil || got != want {
		t.Errorf("err %v, got:\n%s", err, got)
	}
}

// A car of a merge train and a later main have several merge bases.
func TestCheckSinceWorksWithSeveralMergeBases(t *testing.T) {
	root := project(t, good, goodDoc+"An old case.\n", goodTest, goodCode)
	gitIn(t, root, "init", "-q", "-b", "main")
	gitIn(t, root, "add", ".")
	gitIn(t, root, "commit", "-qm", "old")
	for _, branch := range []string{"x", "y"} {
		gitIn(t, root, "switch", "-qc", branch, "main")
		write(t, root, "docs/"+branch+".md", "Text.\n")
		gitIn(t, root, "add", ".")
		gitIn(t, root, "commit", "-qm", branch)
		gitIn(t, root, "tag", "first-"+branch)
	}
	gitIn(t, root, "merge", "-qm", "x into y", "first-x")
	gitIn(t, root, "switch", "-q", "x")
	gitIn(t, root, "merge", "-qm", "y into x", "first-y")
	write(t, root, "docs/x.md", "Text.\nA new case.\n")

	out, err := runIn(root, "check", "-since", "y")
	if want := "docs/x.md:2: \"case\" is banned, use \"Order\"\n1 problems\n"; !errors.Is(err, errProblems) || out != want {
		t.Fatalf("err %v, out:\n%s", err, out)
	}
}

func TestContextOfAPartOfAnIDGivesTheRulesUnderIt(t *testing.T) {
	norm := strings.Replace(good, "rules:\n", "rules:\n  PAY-2.1: { text: A refund has a reason., untested: Later. }\n  PAY-2.2: { text: A refund has an author., untested: Later. }\n  PAY-20: { text: Text., untested: Later. }\n", 1)
	for name, want := range map[string]string{
		"pay-2": "# PAY-2\n\nNo rule has this ID. These rules begin with it.\n\n- PAY-2.1. A refund has a reason. (untested: Later.)\n- PAY-2.2. A refund has an author. (untested: Later.)\n",
		"PAY":   "# PAY\n\nNo rule has this ID. These rules begin with it.\n\n- PAY-2.1. A refund has a reason. (untested: Later.)\n- PAY-2.2. A refund has an author. (untested: Later.)\n- PAY-20. Text. (untested: Later.)\n",
	} {
		if out, err := runNorm(t, norm, goodDoc, goodTest, "context", name); err != nil || out != want {
			t.Errorf("%s: err %v, out:\n%s", name, err, out)
		}
	}
	// A word in small letters is a word to search for, not the letters of an ID.
	if out, err := runNorm(t, norm, goodDoc, goodTest, "context", "pay"); err == nil {
		t.Errorf("out:\n%s", out)
	}
}
