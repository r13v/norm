import { join } from "node:path"
import { check } from "./lab.ts"
import { tasks } from "./tasks.ts"

type Context = { vars: { task: string }; providerResponse: { metadata: { workingDir: string } } }
/** Both assertions of a run read one report. */
const reports = new Map<string, ReturnType<typeof check>>()

async function grade(kind: "done" | "rule", { vars, providerResponse }: Context) {
	const task = tasks.find((t) => t.id === vars.task)
	if (!task) throw new Error(`no task ${vars.task}`)
	const dir = providerResponse.metadata.workingDir
	if (!reports.has(dir)) reports.set(dir, check(dir, task))
	const { pass, fail } = (await reports.get(dir)) as Awaited<ReturnType<typeof check>>
	const checks = await Bun.file(join(import.meta.dirname, "checks.json")).json()
	const missed = (checks[task.id][kind] as string[]).filter((name) => !pass.has(name))
	return {
		pass: missed.length === 0,
		score: missed.length === 0 ? 1 : 0,
		reason: missed.map((name) => `${name}: ${fail.get(name) ?? "did not run"}`).join("\n") || "ok",
	}
}
export const done = (_: string, context: Context) => grade("done", context)
export const rule = (_: string, context: Context) => grade("rule", context)
