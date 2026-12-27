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
    ./run.sh eval -c drift.config.ts -j 4           # do the rules stay true when the code changes?
    ./run.sh view

`EVAL_MODEL` and `EVAL_EFFORT` choose another model and effort.

## Results

Screening, 2026-12-27, Claude Opus 5.6 with medium effort, one run of each task in the arm `none`: the agent broke the rule in 9 of 10 tasks and wrote a working function in all of them. The tenth task, validation by `mode`, is removed.

Comparison, 2026-12-27, the same agent, one run of each of the 9 tasks in the arms `md` and `norm`:

| Arm | Rule kept | Function works | List price a run | Median time |
|---|---|---|---|---|
| `none` (screening) | 0 of 9 | 9 of 9 | | |
| `md` | 9 of 9 | 9 of 9 | $0.70 | 101 s |
| `norm` | 9 of 9 | 8 of 9 | $0.75 | 103 s |

- Written rules help: without them the agent broke each of these rules. The tasks were selected for that.
- This set shows no advantage of `norm` over Markdown. Both arms are at the maximum, so it cannot show one.
- The one failure is a fault of the check. The agent measured time with `performance.now()`, and the hidden test moves only `Date.now()`. With a test that moves both clocks, the same code passes. The request now names the clock; the task has not run again.

### Do the rules stay true?

`drift.config.ts` asks for 7 changes of the complete code that make a rule or a term false. The request does not mention the rules. `fresh` says that the old text is gone, `works` that types and tests pass. In both arms the agent has the instruction to update the rules: in `AGENTS.md` for `md`, in `norm skill` for `norm`.

2026-12-27, the same agent, one run of each task:

| Arm | Old text gone | Types and tests pass | List price a run |
|---|---|---|---|
| `md` | 7 of 7 | 7 of 7 | $0.51 |
| `norm` | 7 of 7 | 7 of 7 | $0.53 |

- This set shows no advantage of `norm` either. The agent updated the rules by itself, and `norm check` had nothing to report.
- When only the code changes, `norm check` fails for 2 of the 7 tasks, the rename and the move. For the 5 changes of behaviour it cannot: it does not compare the meaning of a rule with the code.

## Files

- `tasks.ts`: what is cut out, the request, and `naive`, the function without the rule. `calibrate.ts` runs the checks on the real code, on the cut code and on `naive`, and writes `checks.json`.
- `drift-tasks.ts`, `drift-check.ts`, `drift.config.ts`: the changes that make a rule false, and their checks.
- `norm/`: the norm of form-please. `build.ts` makes the Markdown of the arm `md` from it.
- `promptfooconfig.ts`: the agent. It runs in a sandbox without network and without your home folder.

## Limits

- A task counts only when an agent breaks its rule without help. So the result is an upper bound of the use, not an average.
- form-please has 12 KB of rules here. In a small set an agent can read everything, which favours Markdown.
- In the arms `md` and `norm`, an empty test names each rule (`test.todo("[HIS-4]")`). The real tests with telling names are cut out.
