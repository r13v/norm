/**
 * Sorts the checks of each task by three versions of the code. `done` fails on the stub and passes without the
 * rule, `rule` fails without the rule. The real code passes both. Writes `checks.json`.
 */
import { rmSync, writeFileSync } from "node:fs"
import { join } from "node:path"
import { apply, check, checkout, LAB } from "./lab.ts"
import { tasks } from "./tasks.ts"

const checks: Record<string, { done: string[]; rule: string[] }> = {}
const queue = [...tasks]
let bad = 0
await Promise.all(
	Array.from({ length: 4 }, async (_, slot) => {
		for (let task = queue.shift(); task; task = queue.shift()) {
			const run = async (version: "real" | "stub" | "naive") => {
				const dir = join(LAB, `calibrate-${slot}`)
				checkout(dir)
				if (version === "stub") apply(dir, task, [...(task.scrub ?? []), ...task.stub])
				if (version === "naive") apply(dir, task, task.naive)
				return check(dir, task)
			}
			const [real, stub, naive] = [await run("real"), await run("stub"), await run("naive")]
			const all = [...real.pass]
			const also = all.filter((name) => task.also?.some((end) => name.endsWith(end)))
			if (also.length !== (task.also?.length ?? 0) || also.some((name) => stub.pass.has(name))) throw new Error(`${task.id}: also`)
			const rule = all.filter((name) => !naive.pass.has(name) || also.includes(name))
			const done = all.filter((name) => !stub.pass.has(name) && !rule.includes(name))
			checks[task.id] = { done, rule }
			const ok = done.length > 0 && rule.length > 0 && rule.length < all.length
			if (!ok) bad++
			console.log(`${ok ? "ok " : "BAD"} ${task.id}: ${done.length} done, ${rule.length} rule; real ${all.length}/${real.fail.size}, stub ${stub.pass.size}, naive ${naive.pass.size}${rule.map((r) => `\n      rule: ${r}`).join("")}${ok ? "" : naive.output.slice(-800)}`)
		}
	}),
)
writeFileSync(join(import.meta.dirname, "checks.json"), `${JSON.stringify(Object.fromEntries(tasks.map((t) => [t.id, checks[t.id]])), null, "\t")}\n`)
// An agent could find the functions in these copies.
for (let slot = 0; slot < 4; slot++) rmSync(join(LAB, `calibrate-${slot}`), { recursive: true, force: true })
process.exit(bad ? 1 : 0)
