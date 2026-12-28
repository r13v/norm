# Norm

Norm keeps what is true about a project in one place, `norm.yaml`: what its words mean, what must always hold, and how things change. It replaces a glossary that only people and models check.

- `norm check` compares the file with the documents, the tests and the code. It also tries every state of the lifecycles and models. It uses no LLM.
- `norm context` gives an agent the part it needs: a topic, a term, a rule, or what to know before a change of a file or a folder.
- `norm transitions` prints a lifecycle as JSON, for a test that replays it against the code.
- `norm chart` prints a lifecycle as a Mermaid chart of its states.
- `norm tag` puts the ID of a rule into the names of its tests, or into a comment after the name of a Go or Python test.
- `norm draft` prints a draft of a topic from the tests of a folder, to start a norm or to find what a norm does not state yet.

Run `norm` for the commands with examples.

## Install

Take a binary from the [releases](https://github.com/r13v/norm/releases), or use mise or Go 1.27.5 or later:

    mise use github:r13v/norm
    go install github.com/r13v/norm@latest

### With a coding agent

Paste this to your agent, in the project:

```text
Start a norm for this project. Install norm if it is missing (https://github.com/r13v/norm),
run `norm skill` and follow its section "Starting a norm".
```

`norm skill` prints the guide for agents: what to do before and after a change, and how to write and start a norm.

## Example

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
      belongs to: { to: Order, count: "1" }

rules:
  ORD-1: A closed order takes no new item.
```

Terms and rules are enough for most projects. `check` reports a rule that no test names, a test or a document that names a rule which does not exist, a document that repeats a rule, a banned word, and more.

A larger project can split the file into topics, tie terms to symbols of Go, Python and TypeScript code, and describe a **lifecycle**: norm then tries every order of its events and shows a shortest way to break a rule:

    rule ORD-4 breaks: (freeze: off, status: none) → freeze sales → open → resume → (freeze: on, status: active)

[The norm file](skill/references/norm-yaml.md) describes all fields, what `check` reports, and the limits. `norm skill references/norm-yaml.md` prints the same.

For workers, queues, retries and leases, write a **model** in TLA+. `norm check` runs it without Java and links it to the rule: [Models](skill/references/norm-yaml.md#models).

## In a project with old documents

A word that you ban today is in a hundred old lines. `norm check -since main` reports banned words only on the lines that changed since the branch left `main`, uncommitted ones and new files included. The rest of the check stays complete. It needs the Git history back to that point.

It also prints the rules that the tests of the changed files name, before the result line. An agent that runs the check at the end of a change reads the rules of its change without a question.

## License

[MIT](LICENSE)
