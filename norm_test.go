package main

import (
	"bytes"
	"errors"
	"os"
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
tests: ["**/*_test.go"]
index: [code.scip]
except:
  - { word: case, phrase: in any case, because: Plain English. }
  - { word: case, in: "src/old/*", because: History. }
terms:
  Order:
    is: What a customer buys.
    banned: [case, покупка]
    code: ["src/order.ts#Order", "src/order.ts#Order.close"]
  Item:
    is: One product in it.
    links:
      belongs to: { to: Order, count: "1" }
lifecycles:
  Order status:
    about: [Order]
    start: { freeze: "off", status: active }
    events:
      freeze:
        - { when: { status: active }, set: { freeze: "on", status: paused } }
        - { set: { freeze: "on" } }
      close:
        - { when: { status: [active, paused] }, set: { status: closed } }
    never:
      ORD-1: [{ freeze: "on", status: active }]
invariants:
  ORD-1:
    about: [Order, Item]
`

// goodTest names the rule and the lifecycle.
const goodTest = "// ORD-1\ntransitions(\"Order status\")"

const goodDoc = "- ORD-1. A closed order takes no new item.\n" +
	"- API-1. A rule of another part of the project.\n" +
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
	if err != nil || out != "ok: 2 terms, 1 lifecycles, 1 invariants\n" {
		t.Fatalf("err %v, out:\n%s", err, out)
	}
}

const lifecycleProblem = `lifecycle "Order status": `

func TestCheckReportsExactlyTheBrokenPart(t *testing.T) {
	for name, c := range map[string]struct{ old, new, doc, test, want string }{
		"link to an unknown term":     {old: "to: Order", new: "to: Incident", want: `term "Item": link "belongs to" goes to unknown term "Incident"`},
		"unknown count":               {old: `count: "1"`, new: "count: many", want: `term "Item": link "belongs to" has count "many", want one of 1, 0..1, 0..n, 1..n`},
		"missing count":               {old: `, count: "1"`, new: "", want: `term "Item": link "belongs to" has count "", want one of 1, 0..1, 0..n, 1..n`},
		"no definition":               {old: "is: One product in it.", new: `is: ""`, want: `term "Item": no definition`},
		"terms differ by case":        {old: "  Item:\n", new: "  order: { is: Twin. }\n  Item:\n", want: `term "order": differs from "Order" only by case`},
		"banned word is a term":       {old: "terms:\n", new: "terms:\n  Case: { is: A twin. }\n", want: `term "Order": banned word "case" already belongs to "Case"`},
		"word banned by two terms":    {old: "is: One product in it.", new: "is: One product in it.\n    banned: [case]", want: `term "Order": banned word "case" already belongs to "Item"`},
		"broken rule":                 {old: "      close:\n", new: "      restart: [{ set: { status: active } }]\n      close:\n", want: lifecycleProblem + `ORD-1 breaks: (freeze: off, status: active) → freeze → restart → (freeze: on, status: active)`},
		"rule broken at the start":    {old: "start: { freeze: \"off\"", new: "start: { freeze: [\"off\", \"on\"]", want: lifecycleProblem + `ORD-1 breaks: (freeze: on, status: active) → (freeze: on, status: active)`},
		"case that never applies":     {old: "      close:\n", new: "      close:\n        - { when: { freeze: \"on\", status: active }, set: { status: closed } }\n", want: lifecycleProblem + `event "close", case 1 never applies`},
		"mistyped value":              {old: "[active, paused]", new: "[active, pused]", want: lifecycleProblem + `event "close", case 1: "status" is never "pused"`},
		"mistyped value in never":     {old: "ORD-1: [{ freeze: \"on\"", new: "ORD-1: [{ freeze: \"yes\"", want: lifecycleProblem + `never ORD-1: "freeze" is never "yes"`},
		"unknown variable":            {old: "- { when: { status: [", new: "- { when: { mod: [", want: lifecycleProblem + `event "close", case 1: unknown variable "mod"`},
		"variable without a start":    {old: "set: { status: closed }", new: "set: { status: closed, by: you }", want: lifecycleProblem + `event "close", case 1: sets "by", which has no start value`},
		"case without an effect":      {old: ", set: { status: closed }", new: "", want: lifecycleProblem + `event "close", case 1: sets nothing`},
		"value left out":              {old: "set: { status: closed }", new: "set: { status: }", want: lifecycleProblem + `event "close", case 1: sets "status" to no value`},
		"start value left out":        {old: "start: { freeze: \"off\"", new: "start: { x: , freeze: \"off\"", want: lifecycleProblem + `start: "x" has no value`},
		"blank start value":           {old: "start: { freeze: \"off\"", new: "start: { x: \"\", freeze: \"off\"", want: lifecycleProblem + `start: "x" has no value`},
		"no start":                    {old: "    start: { freeze: \"off\", status: active }\n", new: "", want: lifecycleProblem + "no start"},
		"never without a condition":   {old: "[{ freeze: \"on\", status: active }]", new: "[]", want: lifecycleProblem + "never ORD-1: no condition"},
		"never with an empty one":     {old: "[{ freeze: \"on\", status: active }]", new: "[{}]", want: lifecycleProblem + "never ORD-1: empty condition"},
		"empty list of values":        {old: "[active, paused]", new: "[]", want: lifecycleProblem + `event "close", case 1: "status" has no value`},
		"never of an unknown rule":    {old: "      ORD-1: [{", new: "      ORD-7: [{", want: lifecycleProblem + "never names unknown invariant ORD-7"},
		"lifecycle about no term":     {old: "about: [Order]", new: "about: []", want: lifecycleProblem + "about no term"},
		"lifecycle about an unknown":  {old: "about: [Order]", new: "about: [Run]", want: lifecycleProblem + `about unknown term "Run"`},
		"banned word in an event":     {old: "      close:\n", new: "      close case:\n", want: lifecycleProblem + `"close case": "case" is banned, use "Order"`},
		"banned word in a value":      {old: "set: { status: closed }", new: "set: { status: closed case }", want: lifecycleProblem + `"closed case": "case" is banned, use "Order"`},
		"no events":                   {old: good[strings.Index(good, "    events:"):strings.Index(good, "invariants:")], new: "", want: lifecycleProblem + "no events"},
		"event without cases":         {old: "      close:\n", new: "      open: []\n      close:\n", want: lifecycleProblem + `event "open" has no cases`},
		"empty reason":                {old: "    about: [Order]\n", new: "    about: [Order]\n    untested: \" \"\n", test: "// ORD-1 \"Order status'", want: lifecycleProblem + "no test names it"},
		"lifecycle without a test":    {test: "// ORD-1, Order status", want: lifecycleProblem + "no test names it"},
		"stale untested lifecycle":    {old: "    about: [Order]\n", new: "    about: [Order]\n    untested: Later.\n", want: lifecycleProblem + "marked untested, but a test names it"},
		"invariant about no term":     {old: "about: [Order, Item]", new: "about: []", want: "invariant ORD-1: about no term"},
		"invariant about an unknown":  {old: "about: [Order, Item]", new: "about: [Run]", want: `invariant ORD-1: about unknown term "Run"`},
		"rule without a document":     {doc: "In any case, nothing.", want: "invariant ORD-1: no document states it"},
		"rule stated twice":           {doc: goodDoc + "- ORD-1. Another text.", want: "docs/a.md:8: states ORD-1 again, first at docs/a.md:1"},
		"rule not in the norm":        {doc: goodDoc + "- ORD-2. A new rule.", want: "docs/a.md:8: rule ORD-2 is not in the norm"},
		"unknown code":                {old: "#Order.close", new: "#Order.shut", want: `term "Order": no code src/order.ts#Order.shut`},
		"code without a name":         {old: "#Order.close", new: "", want: `term "Order": no code src/order.ts`},
		"exception for a free word":   {old: "word: case, phrase: in any case", new: "word: run, phrase: in any run", doc: "- ORD-1. Text.", want: `except 1: no term bans "run"`},
		"exception without a reason":  {old: "because: Plain English.", new: "", doc: "- ORD-1. Text.", want: "except 1: no because"},
		"exception for everything":    {old: "phrase: in any case, ", new: "", doc: "- ORD-1. Text.", want: "except 1: needs in or phrase"},
		"exception with a bad glob":   {old: "phrase: in any case", new: "in: \"[\"", doc: "- ORD-1. Text.", want: `except 1: bad glob "["`},
		"phrase without the word":     {old: "in any case", new: "in any way", doc: "- ORD-1. Text.", want: `except 1: phrase "in any way" does not contain "case"`},
		"unused exception":            {doc: "- ORD-1. Text.", want: `except "case" (in "", phrase "in any case"): allows nothing, remove it`},
		"word next to its exception":  {doc: goodDoc + "In any case the case closes.", want: `docs/a.md:8: "case" is banned, use "Order"`},
		"banned word in a definition": {old: "One product in it.", new: "One product of a case.", want: `term "Item": "case" is banned, use "Order"`},
		"banned word in a document":   {doc: goodDoc + "The Cases close.", want: `docs/a.md:8: "case" is banned, use "Order"`},
		"banned Cyrillic word":        {doc: goodDoc + "Это покупка.", want: `docs/a.md:8: "покупка" is banned, use "Order"`},
		"invariant without a test":    {test: "'Order status'", want: "invariant ORD-1: no test names it"},
		"test names a removed rule":   {test: goodTest + "\n// ORD-9", want: "pkg/a_test.go:3: names unknown invariant ORD-9"},
		"a longer ID is another rule": {test: goodTest + "\n// ORD-1.2", want: "pkg/a_test.go:3: names unknown invariant ORD-1.2"},
		"stale untested mark":         {old: "    about: [Order, Item]", new: "    untested: Too slow.\n    about: [Order, Item]", want: "invariant ORD-1: marked untested, but a test names it"},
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
	norm := good + "    untested: Too slow.\n"
	if out, err := runNorm(t, norm, goodDoc, "`Order status`", "check"); err != nil {
		t.Fatalf("err %v, out:\n%s", err, out)
	}
}

func TestCheckRefusesAFileItCannotTrust(t *testing.T) {
	for name, c := range map[string]struct{ old, new, want string }{
		"unknown key":           {"banned:", "baned:", "baned"},
		"repeated term":         {"  Item:\n", "  Order: { is: Twin. }\n  Item:\n", "Order"},
		"empty when":            {"- { set: { freeze: \"on\" } }", "- { when: , set: { freeze: \"on\" } }", "when is empty"},
		"number in a list":      {"status: [active, paused]", "status: [active, 1.10]", "value 1.1 is not text"},
		"number in set":         {"set: { status: closed }", "set: { status: 1.10 }", "value 1.1 is not text"},
		"repeated variable":     {"set: { status: closed }", "set: { status: closed, status: active }", "status"},
		"unknown key in a case": {"- { set: { freeze: \"on\" } }", "- { sets: { freeze: \"on\" } }", "sets"},
		"removed key":           {"    banned:", "    starts: [active]\n    banned:", "starts"},
		"glob without a match":  {"docs/*.md", "doc/*.md", "matches no file"},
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

## Links

- Item belongs to Order (1)

## Lifecycle: Order status

At the start, freeze is off and status is active. An event changes nothing when none of its cases fits; the first that fits applies.

- close: when status is active or paused → status: closed
- freeze: when status is active → freeze: on, status: paused
- freeze: always → freeze: on
- never (ORD-1): freeze is on and status is active

## Must hold

- ORD-1. A closed order takes no new item.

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

func TestContextNamesTheRightTermForABannedWord(t *testing.T) {
	_, err := runNorm(t, good, goodDoc, "", "context", "Case")
	if err == nil || err.Error() != `"Case" is banned, use "Order"` {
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
	out, err := runNorm(t, good, goodDoc, goodTest, "transitions", "Order status")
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
	norm := strings.Replace(good, "[{ freeze: \"on\", status: active }]", "[{ status: active }]", 1)
	if out, err := runNorm(t, norm, goodDoc, goodTest, "transitions", "Order status"); err != nil || !strings.HasPrefix(out, "[{") {
		t.Fatalf("err %v, out:\n%s", err, out)
	}
}

func TestTransitionsRefuseAnUnusableLifecycle(t *testing.T) {
	for name, c := range map[string]struct{ norm, lifecycle, want string }{
		"unknown name":   {good, "order", `unknown lifecycle "order"`},
		"mistyped value": {strings.Replace(good, "[active, paused]", "[active, pused]", 1), "Order status", `"status" is never "pused"`},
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
		Never: map[string][]Condition{"X-1": {{"n": {"bad"}}}},
	}
	if got := l.check(); len(got) != 1 || got[0] != "X-1 breaks: (n: 0) → a → z → (n: bad)" {
		t.Fatalf("got %q", got)
	}
}

func TestCheckAcceptsANormWithoutInvariants(t *testing.T) {
	norm, _, _ := strings.Cut(good, "    never:")
	out, err := runNorm(t, norm, goodDoc, "\"Order status\" utf-8", "check")
	if err != nil || out != "ok: 2 terms, 1 lifecycles, 0 invariants\n" {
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
		if got := l.check(); len(got) != 1 || got[0] != want {
			t.Fatalf("want %q, got %q", want, got)
		}
	}
}
