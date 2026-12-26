# Evals

Does an agent keep the rules of a project, and does `norm` help more than the same rules in Markdown?

An agent writes again a function that was cut out of [form-please](https://github.com/r13v/form-please), a TypeScript library with many decisions that the code does not explain. The request says what the function does and not which rule it must keep. There are three arms:

- `none`: no document states the rules;
- `md`: the rules and terms are in `docs/rules/*.md`, and `AGENTS.md` points there;
- `norm`: the same texts are in `norm.yaml`, and `AGENTS.md` says what `norm skill` recommends.

The checks are tests of form-please that the agent does not see. `done` says that the function works, `rule` that it keeps the rule.

## Run

You need Go, [mise](https://mise.jdx.dev) and Claude Code with a login. A run of one task in one arm takes one to five minutes and costs about $0.8 at list price.

    mise install
    bun install
    bun build.ts                                    # the fixtures, after each change of norm, a task or a rule
    bun calibrate.ts                                # proves the checks, after each change of a task
    ./run.sh eval --filter-providers none -j 4      # screening: does an agent break the rule at all?
    ./run.sh eval --repeat 3 -j 4
    ./run.sh view

`EVAL_MODEL` and `EVAL_EFFORT` choose another model and effort.

## Results

Screening, 2026-12-27, Claude Opus 5.6 with medium effort, one run of each task in the arm `none`: the agent broke the rule in 9 of 10 tasks and wrote a working function in all of them. The tenth task, validation by `mode`, is removed. The three arms are not compared yet.

## Files

- `tasks.ts`: what is cut out, the request, and `naive`, the function without the rule. `calibrate.ts` runs the checks on the real code, on the cut code and on `naive`, and writes `checks.json`.
- `norm/`: the norm of form-please. `build.ts` makes the Markdown of the arm `md` from it.
- `promptfooconfig.ts`: the agent. It runs in a sandbox without network and without your home folder.

## Limits

- A task counts only when an agent breaks its rule without help. So the result is an upper bound of the use, not an average.
- form-please has 12 KB of rules here. In a small set an agent can read everything, which favours Markdown.
- In the arms `md` and `norm`, an empty test names each rule (`test.todo("[HIS-4]")`). The real tests with telling names are cut out.
