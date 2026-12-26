---
name: norm
description: Read and keep the norm of a project - its terms, rules and lifecycles in norm.yaml, checked against the documents, tests and code by the `norm` CLI. Use before changing code or writing a spec in a project that has a norm.yaml, when a rule or a term of such a project changes, or when the user asks to start a norm.
---

# Norm: guide for agents

`norm.yaml` is the only place that says what the words of a project mean, what must always hold, and how things change. Tests and documents name a rule by its ID, such as `ORD-1`. `norm check` compares all of them without an LLM.

## Before a change

Find the rules first: code that breaks one can look right and pass the tests.

1. `norm context src/orders/close.ts` for each file or folder that you are about to change. It gives the terms whose code is there and the rules that its tests name.
2. `norm context` prints the topics and their terms. Take the topic or the term that the task is about: `norm context orders`, `norm context "Order line"`. A new file has no tests yet, so this is the only way to its rules.
3. `norm context ORD-1` prints a rule in full, with its terms and the tests that name it. A line that ends in `…` is only the beginning of a rule.

Read the whole answer. Do not print it in one command with other files: a long output can be cut before the rule that you need.

"No test of it names a rule" does not mean that no rule applies. Look at the topic.

When the task contradicts a rule, do not choose silently. Tell the user which rule, and ask which of the two is wrong.

## After a change

1. Name the rule in the title of the test that proves it, in the way of the other tests of the project (`mark` in `norm.yaml` shows it): `test("a closed order refuses an item [ORD-1]", …)`.
2. Change the norm in the same change when a rule, a term or a lifecycle changed.
3. Run `norm check`. In a project with old banned words, run `norm check -since main`: it reports banned words only on the changed lines.

`check` proves that a test names the rule, not that it checks the rule. That part is yours.

## Writing the norm

Run `norm skill references/norm-yaml.md` before you edit `norm.yaml` or a topic: it has every field and what `check` reports.

- A **term** is a word that people of the project use and could misunderstand. `is` says what it is, in one or two sentences, not how the code does it.
- A **rule** is one thing that must always hold and that a test can prove. Say what holds, and the case where a reader would guess wrong. Leave out how it is implemented and what the code already makes obvious.
- `banned` is for a word that is always wrong in this project. A word that is right for something else goes to `avoid`.
- Use a **lifecycle** only where several events change the same state.
- Never give an ID to another rule. Tests and documents name the old one.
- Other documents give the ID and do not repeat the text.
- Do not write `untested` to silence `check`. It needs a reason why no test can prove the rule.

## Starting a norm

1. Look for what is already written: a glossary, specs, decision records, long comments, and tests with telling names.
2. Write `norm.yaml` with `docs`, `tests` and `code`, five to ten terms, and the rules that somebody already broke or that a newcomer would break. Move the rules here from the documents, do not copy them.
3. Add the IDs to the tests that prove the rules. Ask the user about a rule that no test proves and that the code contradicts.
4. Run `norm check` until it is clean, and add it to CI.
5. Add to the `AGENTS.md` or `CLAUDE.md` of the project:

```markdown
The rules and terms of this project are in `norm.yaml`. Before you change a file, run `norm context <file>`. After the change, run `norm check`. `norm skill` explains the rest.
```
