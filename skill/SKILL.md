---
name: norm
description: Read and maintain norm.yaml, the file with the terms, rules and lifecycles of a project. The `norm` CLI checks it against the documents, tests and code. Use before you change code or write a spec in a project that has a norm.yaml, when a rule or a term changes, or when the user asks to start a norm.
---

# Norm: guide for agents

The norm is `norm.yaml` and the files that it includes. It contains the terms, rules and lifecycles of a project. Each rule has an ID, such as `ORD-1`. Tests and documents refer to a rule by its ID.

## Before a change

1. For each file that you will change, run `norm context <file>`. It prints the terms whose code is in the file, the terms whose code the file uses, and the rules that the tests of the file name. A folder also works. If the output gives only the ID of a rule that can apply, do step 5.
2. Run `norm context`. It prints the topics and their terms.
3. For each topic or term of the task, run `norm context <name>`, for example `norm context orders` or `norm context "Order line"`. A new file has no tests, so step 1 finds no rules for it.
4. To find a rule about something else, run `norm context <word>`, for example `norm context refund`. If the word is not a name, the output gives the terms and rules that contain it. A synonym is not found: try the words of the project.
5. If a rule ends in `…` or you see only its ID, run `norm context <ID>`. It prints the full rule, its terms and the tests that name it. The start of an ID also works: `norm context ORD-2` prints `ORD-2.1` and `ORD-2.2`, and `norm context ORD` prints all rules of `ORD`.

One command can have several names: `norm context ORD-1 ORD-2 "Order line"`.

Run each `norm context` command separately from commands that print other files. Your tool can cut a long output, and the cut part can contain a rule.

If the output says "No term names its code or the code that it uses, and no test of it names a rule", a rule can still apply. Read the topic.

If the task contradicts a rule, stop. Give the user the ID and the text of the rule, and ask which one to change: the task or the rule.

## After a change

1. For each rule that the change affects, make sure that a test proves it. Put the ID in the test in the format that `mark` in `norm.yaml` defines, for example `test("a closed order refuses an item [ORD-1]", …)`.
2. If a rule, a term or a lifecycle changed, update the norm in the same change.
3. Run `norm check -since main`. It counts banned words only on the lines that you changed. It also prints the rules that the tests of the changed files name: read each rule and make sure that your change keeps it.
4. Correct each reported problem.

If `norm check` prints that a rule breaks in a model, find these steps in the code before you change anything: the design or the model is wrong. If you change code that an action of a model names, change the model too.

`norm check` finds the ID in a test. It does not run the test and does not know what the test proves.

## Writing the norm

`norm context` is the way to read the norm. You do not need to know its files. Open a file only to edit it: the line `Defined in:` of a topic, a term or a rule gives the place.

Before you edit the norm, run `norm skill references/norm-yaml.md`. It describes all fields and all problems that `norm check` reports.

- **Term**: add a word that has a special meaning in the project. In `is`, write what the thing is, in one or two sentences. Do not describe the code.
- **Rule**: write one statement that must always be true and that a test can prove. Include the exception or the edge case. Do not describe the implementation.
- **`banned`**: add a word that is wrong everywhere in the project. If the word is correct for another thing, add it to `avoid`.
- **`except`**: add an exception when a banned word is correct in some files or inside a phrase with another meaning, for example "in this case" for the banned word "case". Write the reason in `because`. Do not change correct text to remove the word.
- **Lifecycle**: add one only when several events change the same state.
- **Model**: write a TLA+ model for a rule that the order of events of several workers, retries or timeouts can break. `norm check` tries every order. The section "Models" of the reference has an example.
- **ID**: do not use the ID of a deleted rule again. Old tests and documents can still name it.
- **Documents**: write the ID of the rule, not its text.
- **`untested`**: use it only when a test cannot prove the rule. Write the reason.

## Adding a topic

1. Run `norm draft <folder>` for the folder of the topic. With a norm, it prints only what the norm does not have: the tests that name no rule, and the definitions that are the code of no term.
2. Create `norm/<topic>.yaml`. Do not give the file the name of a term: for the term `Order`, name the file `orders.yaml`.
3. Write `is`, the terms and the rules as "Writing the norm" says; `norm skill references/norm-yaml.md` gives the fields. The draft is material: join the lines that state one rule, and number the rules yourself. Use a prefix that no other topic has; the draft makes one from the name of the folder.
4. Put the ID of each rule into the names of the tests that prove it: `norm tag ORD-1 src/order.test.ts:12 src/order.test.ts:30` does it, and the draft gives the lines. In a Go or Python test the ID goes into a comment on the line of the name: `def test_closes(self):  # [ORD-1]`. A test can name several rules: `[ORD-1] [ORD-2]`. Name a rule only in a test that fails when the rule is broken.
5. Run `norm check` and correct the problems until it prints `ok`.
6. Run `norm draft <folder>` again. It prints the tests that still name no rule. A test that states no rule can stay there.
7. Read the list "No test calls these" at the end of the draft: the functions and methods of the folder that other code uses and no test calls. Their behavior is in no rule. For each one, write a test and a rule, or tell the user that it has none. The list goes by names. It leaves out a method when a test of its type calls a method of another type that has the same name.

## Starting a norm

1. Read the glossary, the specs, the decision records, the code comments and the test names of the project.
2. Create `norm.yaml` with `docs`, `tests` and `code`.
3. Run `norm draft <folder>` for a folder that has tests. It prints a draft of a topic: a rule for each test, and a term for each definition of the folder that a test and other code use. Tests of one group that start with the same three words are one rule. The draft is material, not a topic: `norm draft` checks nothing.
4. Add five to ten terms. Write what each one is in the words of the product, not of the code.
5. Add the rules that the code does not make clear. Move their text from the documents to the norm, and leave the ID in the document. From the draft, join the test names that state one rule, and remove the ones that state none.
6. Add the ID of each rule to the tests that prove it.
7. If the code contradicts a rule, ask the user which one is correct.
8. Run `norm check` and correct the problems until it prints `ok`.
9. Add `norm check` to the CI.
10. Add this text to `AGENTS.md` or `CLAUDE.md`:

```markdown
The rules and terms of this project are in `norm.yaml`. Before you change a file, run `norm context <file>`. After the change, run `norm check`. For more instructions, run `norm skill`.
```
