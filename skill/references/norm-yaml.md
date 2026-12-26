# The norm file

`norm.yaml` lies in the root of the project. An unknown, repeated or empty key is an error, so a slip cannot hide a rule. Put a text in quotes when it has a colon with a space after it, or a comma inside `{ … }`. All globs are from the project root, except `include`, which starts at the folder of `norm.yaml`. A glob that matches no file is an error too.

```yaml
include: ["norm/*.yaml"]          # topics, see below
docs: ["README.md", "docs/**/*.md"]
code: ["src/**/*.ts"]             # Go, Python and TypeScript
tests:
  - files: "src/**/*.test.ts"
    mark: '\[[A-Z]+-[^\]]*\]'     # where a test names its rules: "Closing is final [ORD-1]"

except:                           # an exception that allows nothing is an error
  - { word: purchase, in: "src/migrations/*", because: A migration keeps old names. }
  - { word: purchase, phrase: purchase department, because: The name of a team. }

terms:
  Order:
    is: What one customer buys at once.
    banned: [purchase]            # wrong everywhere: check reports it
    avoid: [cart, invoice]        # wrong for an order, right for something else: only context shows it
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
| `include` | Files of topics. |
| `docs` | Documents to check for banned words and rule IDs. Code blocks are skipped. |
| `code` | Source files. Norm parses them itself, there is nothing to install or to build before. |
| `tests[].files` | One glob of test files. |
| `tests[].mark` | A regular expression of the place where a test names its rules, so an ID in a comment proves nothing. Without it, an ID anywhere in the file counts. |
| `except[]` | Allows a banned `word` in the files `in`, inside a `phrase`, or both. `because` is required. |

## Terms

At least one term is required.

| Field | Meaning |
|---|---|
| `is` | The definition. Required. |
| `banned` | Words that are wrong everywhere: in the norm, the documents and the code. |
| `avoid` | Words that are wrong for this term only. `norm context` shows them, `check` does not search for them. |
| `links` | Name of the link → `{ to: Term, count: "1" }`. `count` is `1`, `0..1`, `0..n` or `1..n`, in quotes. |
| `code` | Symbols that implement the term, as `path#Name` or `path#Type.member`, in Go also `path#Type.Method`. Each must exist. |
| `lifecycle` | See below. |

## Rules

An ID is two or more capital letters, a dash and a number: `ORD-1`, `ORD-1.2`. A rule is only its text, or an object:

| Field | Meaning |
|---|---|
| `text` | One thing that must always hold, in at most 60 words. A longer one is several rules. |
| `about` | Terms that the text does not name itself. |
| `never` | A forbidden state of one lifecycle, see below. |
| `untested` | The reason why no test names the rule. |

`check` reports

- a rule that no test names and that has no `untested`, and a rule that has both;
- a test, a document or a rule that names a rule which does not exist;
- a document that states a rule as `- ORD-1. …`: the text lives in the norm, other places give the ID;
- a banned word;
- a link or a rule about an unknown term, and a missing symbol of `code`.

## Topics

When the file grows, keep the settings in `norm.yaml` and give each part of the project its own file. With `include: ["norm/*.yaml"]`, this is `norm/billing.yaml`:

```yaml topic
is: From the closed order to the money on the account.
terms:
  Invoice:
    is: What the customer has to pay for one order.
rules:
  BIL-1: An invoice never changes after it was sent.
```

The file is the topic `billing`. It has `is` (required), `terms` and `rules`, nothing else. A term or a rule in two files is an error, and so is a topic with the name of a term.

## Lifecycle

Some rules say that a state must never occur. Norm can find out whether it can. Give the term a **lifecycle**: its variables at the start, and what each event changes. Then say in the rule which state is forbidden:

```yaml
terms:
  Order:
    is: What one customer buys at once.
    lifecycle:
      start: { status: none, freeze: "off" }
      replay: src/order.test.ts
      events:
        open:                                # the first case that fits applies
          - { when: { status: none, freeze: "off" }, set: { status: active } }
          - { when: { status: none }, set: { status: paused } }
        freeze sales:
          - { when: { status: active }, set: { status: paused, freeze: "on" } }
          - { set: { freeze: "on" } }
        resume:                              # no case fits: nothing changes
          - { when: { status: paused }, set: { status: active } }

rules:
  ORD-4:
    text: While sales are frozen, no order is active.
    never: { Order: { freeze: "on", status: active } }
```

`check` tries every order of the events and shows a shortest way to break the rule:

    rule ORD-4 breaks: (freeze: off, status: none) → freeze sales → open → resume → (freeze: on, status: active)

Now decide who is wrong: the rule, or the event `resume`.

- A list gives several values: `status: [active, paused]`. In `start` it gives several start states.
- Values are text: put numbers and `true` in quotes.
- `check` also reports a case that can never apply and a value that a variable never has.
- A rule about the past needs a variable that remembers it: "a cancelled order never ships" needs `cancelled before: "yes"`, which the event `cancel` sets.
- A lifecycle has at most 10000 states. Counters, clocks and several workers at once need a real model checker.

### Replay it against the code

The lifecycle is a description, and the code can differ. So a test of the project replays it, and `replay` names its file, which must be one of the `tests`. The test does this:

    for each { from, event, to } of `norm transitions "Order"`:
        put the real system in the state "from" and do the event
        expect the state "to"; when "to" is null, expect "from"

Without such a test, write `untested: the reason` in the lifecycle instead.

## Limits

- Norm does not run tests. It sees only that a test names the rule and that the replay test exists. It does not compare links with the code, and it does not look for states without a way out.
- In code, banned words are searched in the names outside functions and in their comments. Local names, comments inside functions and string literals are not searched. In documents, code spans and URLs are not searched.
- `norm context FILE` finds the rules of a file by the tests that lie in it or import it. Without `code`, only by the tests that lie in it.
- The users of a symbol are found by imports and names, not by types: a local variable with the same name counts too, and nothing is said about the users of a member. Not followed: the names of an `await import(…)`, a default export of an expression such as `memo(View)`, and the `references` of a `tsconfig.json`.
- The parser skips a piece of code with syntax newer than its grammar, and the definitions in it.
