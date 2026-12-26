# Norm

Norm keeps the model of a project in one file, `norm.yaml`: the terms, their links and code, the lifecycles, and what each rule is about. It replaces `GLOSSARY.md`. The texts of the rules stay in the documents.

- `norm check` finds contradictions between the model, the documents, the tests and the code. It uses no LLM. Exit code: 0 clean, 1 problems, 2 the command could not run.
- `norm context TERM` prints the part of the model around one term, for an agent: definition, links, lifecycles, rules, code and who uses it.
- `norm transitions LIFECYCLE` prints every transition as JSON, for a test that replays them against the code.

Install it with Go 1.27.5 or later:

    go install github.com/r13v/norm@latest

## Format

```yaml
docs: ["docs/*.md"]             # where rules are stated and banned words are searched
tests: ["src/**/*.test.ts"]     # where rule IDs are searched
index: [".norm/code.scip"]      # SCIP indexes, as paths from the folder of this file

except:                         # an exception that allows nothing is an error
  - { word: purchase, in: "src/migrations/*", because: A migration keeps old names. }
  - { word: purchase, phrase: purchase department, because: The name of a team. }

terms:
  Order:
    is: What one customer buys at once.
    banned: [purchase]          # never use for this concept
    code: ["src/order.ts#Order", "src/order.ts#Order.close"]   # must exist in the index
  Item:
    is: One product in it.
    links:
      belongs to: { to: Order, count: "1" }   # 1, 0..1, 0..n, 1..n

lifecycles:
  Order status:
    about: [Order]
    start: { freeze: "off", status: none }  # a list of values makes several start states
    events:
      open:                                 # the first case that fits applies
        - { when: { status: none, freeze: "off" }, set: { status: active } }
        - { when: { status: none }, set: { status: paused } }
      enable the freeze:
        - { when: { status: active }, set: { freeze: "on", status: paused } }
        - { set: { freeze: "on" } }
      resume:                               # no case fits: nothing changes
        - { when: { status: paused }, set: { status: active } }
    never:
      ORD-2: [{ freeze: "on", status: active }]   # any of these conditions breaks the rule
    untested: The reason.       # only when no test names the lifecycle

invariants:
  ORD-2: { about: [Order] }
  ORD-3:                        # a document has the line "- ORD-3. A closed order takes no new item."
    about: [Order, Item]
    untested: The reason.       # only when no test names the ID
```

A document rule whose prefix `norm.yaml` knows (`ORD`) must be in `invariants`. Rules with other prefixes are ignored.

## Lifecycles

`check` tries every order of the events and gives a shortest path to a state that breaks a rule. For the example above:

    lifecycle "Order status": ORD-2 breaks: (freeze: off, status: none) → enable the freeze → open → resume → (freeze: on, status: active)

It also reports a case that can never apply and a condition on a value that the variable never has. Values are text: put numbers and `true` in quotes.

A rule about the past needs a variable that remembers it: "a cancelled order never ships" needs `cancelled before: "yes"`, which the event `cancel` sets.

The model can differ from the code, so a test of the project replays the transitions. It names the lifecycle in quotes, and `check` demands that:

    for each { from, event, to } of `norm transitions "Order status"`:
        put the real system in the state "from" and do the event
        expect the state "to"; when "to" is null, expect "from"

## Index

Build the index from the project root before `norm check`:

    scip-typescript index --output .norm/code.scip
    scip-go index --output .norm/go.scip ./...

`check` refuses an index that is older than a file in it. `context` reads the index as it is, so its users of a symbol can lag behind the code.

## Limits

- Norm does not run the rules. A test of the project does; Norm sees only that the test names the ID.
- Norm does not run the replay of a lifecycle. It sees only that a test names the lifecycle. It does not compare links with the code.
- A lifecycle has only variables with a few named values, at most 10000 states. Counters, clocks and several workers at once need a real model checker. It does not look for states without a way out.
- In code, banned words are searched in the names that other files can see and in their comments. Local names, comments inside functions and string literals are not searched.
- A new file that is not in the index is not noticed until the index is built again.
- In the documents, code spans, code blocks and URLs are skipped.
