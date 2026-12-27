# The norm file

Put `norm.yaml` in the root of the project.

- An unknown, repeated or empty key is an error.
- A glob that matches no file is an error.
- The globs of `include` start at the folder of `norm.yaml`. All other globs start at the project root.
- If a text contains a colon and a space, put it in quotes. If a text inside `{ … }` contains a comma, put it in quotes.

```yaml
include: ["norm/*.yaml"]          # topics
docs: ["README.md", "docs/**/*.md"]
code: ["src/**/*.ts"]             # Go, Python and TypeScript
tests:
  - files: "src/**/*.test.ts"
    mark: '\[[A-Z]+-[^\]]*\]'     # where a test names its rules: "Closing is final [ORD-1]"

except:
  - { word: purchase, in: "src/migrations/*", because: A migration keeps old names. }
  - { word: purchase, phrase: purchase department, because: The name of a team. }

terms:
  Order:
    is: What one customer buys at once.
    banned: [purchase]            # wrong everywhere, check reports it
    avoid: [cart, invoice]        # wrong for an order only, check does not report it
    code: ["src/order.ts#Order", "src/order.ts#Order.close"]
  Item:
    is: One product in an order.
    links:
      belongs to: { to: Order, count: "1" }

rules:
  ORD-1: A closed order takes no new item.
  ORD-2:
    text: The total never goes below zero, also after a refund.
    about: [Order]
  ORD-3:
    text: Support answers a refund within a day.
    untested: People do it, not the code.
```

| Field | Meaning |
|---|---|
| `include` | Globs of the topic files. |
| `docs` | Documents. `check` searches them for banned words and rule IDs, except in code blocks. |
| `code` | Source files. Norm parses them, no other tool is necessary. |
| `tests[].files` | One glob of test files. |
| `tests[].mark` | A regular expression for the place of the IDs in a test. An ID in another place, such as a comment, does not count. Without `mark`, an ID anywhere in the file counts. |
| `except[]` | Allows a banned `word` in the files of `in`, inside a `phrase`, or both. `because` is required. An exception that allows nothing is an error. |

## Terms

At least one term is required.

| Field | Meaning |
|---|---|
| `is` | The definition. Required. |
| `banned` | Words that are wrong in the norm, the documents and the code. |
| `avoid` | Words that are wrong for this term only. `norm context` prints them, `check` does not search for them. |
| `links` | The name of each link and its value `{ to: Term, count: "1" }`. `count` is `1`, `0..1`, `0..n` or `1..n`, in quotes. |
| `code` | Symbols that implement the term, as `path#Name` or `path#Type.member`. In Go, a method is `path#Type.Method`. Each symbol must exist. |
| `lifecycle` | The states and events of the term. See "Lifecycle". |

## Rules

An ID is two or more capital letters, a dash and a number: `ORD-1`, `ORD-1.2`. The value of a rule is its text, or an object with these fields:

| Field | Meaning |
|---|---|
| `text` | One statement that must always be true, in at most 60 words. Split a longer text into several rules. |
| `about` | Terms of the rule that the text does not name. |
| `never` | A forbidden state of one lifecycle. See "Lifecycle". |
| `untested` | The reason why no test names the rule. |

`check` reports:

- a rule that no test names and that has no `untested`;
- a rule that only a TypeScript test which does not run names: `it.skip`, `it.todo`, `xit`, or a test in `describe.skip`;
- a rule that has `untested` and that a test names;
- a test, a document or a rule that names a rule which does not exist;
- a line of a document that states a rule, such as `- ORD-1. A closed order …`;
- a banned word;
- a link or a rule that refers to an unknown term;
- a symbol of `code` that does not exist.

`check -since main` also prints the rules of the changed files. These are the rules that the own test of a changed file names: the test beside it with the same name. They are not problems, and the exit code does not change.

## Topics

When `norm.yaml` is long, move the terms and rules of each part of the project to a file of its own. Keep the settings in `norm.yaml`. Example of `norm/billing.yaml` with `include: ["norm/*.yaml"]`:

```yaml topic
is: From the closed order to the money on the account.
terms:
  Invoice:
    is: What the customer has to pay for one order.
rules:
  BIL-1: An invoice never changes after it was sent.
```

The name of the file is the name of the topic, here `billing`. The file can contain only `is` (required), `terms` and `rules`.

These are errors:

- the same term or rule in two files;
- a topic with the name of a term.

## Lifecycle

Use a lifecycle to check a rule that forbids a state. In `start`, give the first value of each variable. In `events`, write what each event changes. In `never` of the rule, write the forbidden state:

```yaml
terms:
  Order:
    is: What one customer buys at once.
    lifecycle:
      start: { status: none, freeze: "off" }
      replay: src/order.test.ts
      events:
        open:                                # the first case that matches applies
          - { when: { status: none, freeze: "off" }, set: { status: active } }
          - { when: { status: none }, set: { status: paused } }
        freeze sales:
          - { when: { status: active }, set: { status: paused, freeze: "on" } }
          - { set: { freeze: "on" } }
        resume:                              # if no case matches, nothing changes
          - { when: { status: paused }, set: { status: active } }

rules:
  ORD-4:
    text: While sales are frozen, no order is active.
    never: { Order: { freeze: "on", status: active } }
```

`check` tries all orders of the events. If an order reaches the forbidden state, `check` prints a shortest one:

    rule ORD-4 breaks: (freeze: off, status: none) → freeze sales → open → resume → (freeze: on, status: active)

Then correct the rule or the event `resume`.

- Use a list for several values: `status: [active, paused]`. A list in `start` makes several start states.
- Values are text. Put numbers and `true` in quotes.
- `check` reports a case that never applies and a value that a variable never has.
- To find a state that the term cannot leave, add `end` with the states where its life can stop: `end: { status: [closed, cancelled] }`. Then `check` reports a state from which no order of events reaches an end, with a shortest way to it.
- `norm chart "Order"` prints the states and the events between them as a Mermaid chart. Give it to the person who decides whether the lifecycle is right.
- For a rule about the past, add a variable that records the event. Example: for "a cancelled order never ships", the event `cancel` sets `cancelled before: "yes"`.
- A lifecycle can have at most 10000 states. For counters, clocks and concurrent workers, use a model checker.

### Replay it against the code

`check` does not compare the lifecycle with the code. Write a test that does, and put its file in `replay`. The file must match a glob of `tests`. The test does this:

    for each { from, event, to } of `norm transitions "Order"`:
        put the real system in the state "from" and do the event
        expect the state "to"; when "to" is null, expect "from"

If there is no such test, write the reason in `untested` of the lifecycle.

## Limits

- Norm does not run tests. It checks only that a test names the rule and that the replay test exists.
- Norm does not compare links with the code.
- Without `end`, Norm does not report a state that no event can leave.
- In code, `check` searches for banned words in the names outside functions and in the comments of these names. It does not search local names, comments inside functions and string literals.
- In documents, `check` does not search code blocks, code spans and URLs for banned words.
- `norm context FILE` finds the rules through the tests. First come the rules of the own test of the file: the test beside it with the same name, such as `close.test.ts` for `close.ts`. Then come the rules of the other tests that import the file. If they are too long, the output gives only their IDs. Without `code`, it does not follow imports.
- `norm context TERM` finds the users of a symbol by imports and names, not by types. A local variable with the same name also counts. It does not print the users of a member.
- Norm does not follow the names of an `await import(…)`, a default export of an expression such as `memo(View)`, and the `references` of a `tsconfig.json`.
- If the grammar of the parser does not know a new syntax, Norm skips that code and the definitions in it.
