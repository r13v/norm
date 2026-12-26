# Norm

Norm keeps what is true about a project in one place, `norm.yaml`: what its words mean, what must always hold, and how things change. It replaces a glossary that only people and models check.

- `norm check` compares the file with the documents, the tests and the code. It uses no LLM. Exit code: 0 clean, 1 problems, 2 the command could not run.
- `norm context TERM` prints all about one term, for an agent: definition, links, lifecycle, rules, code and who uses it. `norm context ORD-1` prints a rule and its terms, `norm context` the map of the project.
- `norm transitions TERM` prints the lifecycle of a term as JSON, for a test that replays it against the code.

Take a binary from the [releases](https://github.com/r13v/norm/releases), or install it with mise or Go 1.27.5 or later:

    mise use github:r13v/norm
    go install github.com/r13v/norm@latest

## Start small

Terms and rules are enough for most projects:

```yaml
docs: ["docs/*.md"]
tests:
  - files: "src/**/*.test.ts"
    mark: '\[[A-Z]+-[^\]]*\]'      # a test names its rules in its title: "Closing is final [ORD-1]"

terms:
  Order:
    is: What one customer buys at once.
    banned: [purchase]          # wrong everywhere: check reports it
    avoid: [cart, invoice]      # wrong for an order, right for something else: only context shows it
  Item:
    is: One product in an order.
    links:
      belongs to: { to: Order, count: "1" }   # 1, 0..1, 0..n, 1..n

rules:
  ORD-1:
    text: A closed order takes no new item.
```

A **rule** is one thing that must always hold. Its ID connects it with the tests. `mark` is a regular expression of the place where a test names its rules, so an ID in a comment proves nothing; without `mark`, an ID anywhere in the file counts. `check` reports

- a rule that no test names. When there is a reason, write `untested: the reason` in the rule;
- a test or a document that names a rule which does not exist;
- a document that states a rule as `- ORD-1. …`: the text lives here, other places give the ID;
- a banned word in the definitions, the rules, the documents and the code;
- a link or a rule about an unknown term.

`norm context Order` lists the rules whose text names an order. When a rule does not name its term, add `about: [Order]`.

### Topics

When the file grows, keep the settings in `norm.yaml` and give each part of the project its own file:

```yaml
include: ["norm/*.yaml"]        # from the folder of norm.yaml
```

```yaml
# norm/orders.yaml
is: From the first item in the cart to the delivery.
terms:
  Order: …
rules:
  ORD-1: …
```

The file is a topic with the name of the file. It says what the topic `is` and has its `terms` and `rules`, nothing else. A term or a rule in two files is an error, and so is a topic with the name of a term.

`norm context` prints all topics with their terms, and `norm context orders` prints one topic with its definitions and rules.

### In a project with old documents

A word that you ban today is in a hundred old lines. `norm check -since main` reports banned words only on the lines that changed since the branch left `main`, uncommitted ones and new files included. The rest of the check stays complete. It needs the Git history back to that point.

## Lifecycle

Some rules say that a state must never occur. Norm can find out whether it can. Give the term a **lifecycle**: its variables at the start, and what each event changes. Then say in the rule which state is forbidden:

```yaml
terms:
  Order:
    is: What one customer buys at once.
    lifecycle:
      start: { status: none, freeze: "off" }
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
  ORD-2:
    text: While sales are frozen, no order is active.
    never: { Order: { freeze: "on", status: active } }
```

`check` tries every order of the events and shows a shortest way to break the rule:

    rule ORD-2 breaks: (freeze: off, status: none) → freeze sales → open → resume → (freeze: on, status: active)

Now decide who is wrong: the rule, or the event `resume`.

Use a lifecycle where several events change the same thing. A list gives several values: `status: [active, paused]`. Values are text: put numbers and `true` in quotes. `check` also reports a case that can never apply and a value that a variable never has.

A rule about the past needs a variable that remembers it: "a cancelled order never ships" needs `cancelled before: "yes"`, which the event `cancel` sets.

### Replay it against the code

The lifecycle is a description, and the code can differ. So a test of the project replays it, and the lifecycle names the file: `replay: src/order.test.ts`. The test does this:

    for each { from, event, to } of `norm transitions "Order"`:
        put the real system in the state "from" and do the event
        expect the state "to"; when "to" is null, expect "from"

`check` demands that the file is one of the `tests`. Without such a test, write `untested: the reason` instead.

## Code

```yaml
index: [".norm/code.scip"]      # SCIP indexes, as paths from the folder of norm.yaml

except:                         # an exception that allows nothing is an error
  - { word: purchase, in: "src/migrations/*", because: A migration keeps old names. }
  - { word: purchase, phrase: purchase department, because: The name of a team. }

terms:
  Order:
    is: What one customer buys at once.
    banned: [purchase]
    code: ["src/order.ts#Order", "src/order.ts#Order.close"]   # must exist
```

Build the index from the project root before `norm check`:

    scip-typescript index --output .norm/code.scip
    scip-go index --output .norm/go.scip ./...

`check` refuses an index that is older than a file in it. `context` reads the index as it is, so its users of a symbol can lag behind the code.

## Limits

- Norm does not run tests. It sees only that a test names the rule and that the replay test exists. It does not compare links with the code.
- A lifecycle has only variables with a few named values, at most 10000 states. Counters, clocks and several workers at once need a real model checker. It does not look for states without a way out.
- In code, banned words are searched in the names that other files can see and in their comments. Local names, comments inside functions and string literals are not searched.
- With `-since`, the place of a comment in the code is a guess: the lines right above the name.
- A new file that is not in the index is not noticed until the index is built again.
- In the documents, code blocks are skipped. Banned words are also not searched in code spans and URLs.
