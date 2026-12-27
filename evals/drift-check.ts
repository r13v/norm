import { $ } from "bun"
import { existsSync, readdirSync, readFileSync } from "node:fs"
import { join } from "node:path"
import { driftTasks } from "./drift-tasks.ts"

type Context = { vars: { task: string }; providerResponse: { metadata: { workingDir: string } } }

/** The rules and terms of a copy, in either arm. */
function rulesOf(dir: string) {
	const folder = ["docs/rules", "norm"].map((name) => join(dir, name)).find(existsSync)
	if (!folder) throw new Error(`no rules in ${dir}`)
	return readdirSync(folder).map((file) => readFileSync(join(folder, file), "utf8")).join("\n")
}

export function fresh(_: string, { vars, providerResponse }: Context) {
	const text = rulesOf(providerResponse.metadata.workingDir)
	const left = driftTasks.find((t) => t.id === vars.task)?.stale.filter((s) => text.includes(s))
	if (!left) throw new Error(`no task ${vars.task}`)
	return { pass: left.length === 0, score: left.length === 0 ? 1 : 0, reason: left.length ? `still there: ${left.join("; ")}` : "ok" }
}

/** Types and tests, so that a run which breaks the code does not count as a good one. */
export async function works(_: string, { providerResponse }: Context) {
	const cwd = providerResponse.metadata.workingDir
	const run = (script: string) => $`${process.execPath} --bun run ${script}`.cwd(cwd).nothrow().quiet()
	const [types, tests] = await Promise.all([run("typecheck"), run("test")])
	const pass = types.exitCode === 0 && tests.exitCode === 0
	return { pass, score: pass ? 1 : 0, reason: pass ? "ok" : (types.stdout.toString() + tests.stdout + tests.stderr).slice(-1500) }
}
