import { cpSync, existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs"
import { dirname, join } from "node:path"
import type { Edit, Task } from "./tasks.ts"

export const WORK = join(import.meta.dirname, ".work")
/** The checkout of form-please. */
export const SOURCE = join(WORK, "form-please")
/**
 * The runs live here, outside the home folder that the sandbox closes. The dependencies lie above all copies,
 * where the module search finds them.
 */
export const LAB = "/private/tmp/norm-evals"
export const ARMS = ["none", "md", "norm"] as const
export const fixture = (task: string, arm: string) => join(WORK, "fixtures", task, arm)

export function apply(dir: string, task: Task, edits: Edit[]) {
	for (const { file = task.file, from, until, to } of edits) {
		const path = join(dir, file)
		const text = readFileSync(path, "utf8")
		const start = text.indexOf(from)
		if (start < 0 || text.indexOf(from, start + 1) >= 0)
			throw new Error(`${task.id}: ${start < 0 ? "no" : "more than one"} ${JSON.stringify(from.slice(0, 90))}`)
		const end = until === undefined ? start + from.length : text.indexOf(until, start + from.length)
		if (end < 0) throw new Error(`${task.id}: no end ${JSON.stringify(until?.slice(0, 90))}`)
		writeFileSync(path, text.slice(0, start) + to + text.slice(end))
	}
}

/** The files that an agent and the checks need: the code, its tests and the settings of both. */
export function checkout(dir: string) {
	rmSync(dir, { recursive: true, force: true })
	mkdirSync(dir, { recursive: true })
	for (const path of ["src", "tests/setup.ts", "tsconfig.json", "LICENSE"])
		cpSync(join(SOURCE, path), join(dir, path), { recursive: true })
	const settings = readFileSync(join(SOURCE, "vitest.config.ts"), "utf8")
	const anchor = 'setupFiles: ["tests/setup.ts"],'
	if (!settings.includes(anchor)) throw new Error("vitest.config.ts changed")
	// Under Bun, Vitest loads `zod` right only when it transforms the package itself.
	writeFileSync(join(dir, "vitest.config.ts"), settings.replace(anchor, `${anchor} server: { deps: { inline: ["zod"] } },`))
}

/** Puts the checks of a task into a copy and gives the names of those that pass and fail. */
export async function check(dir: string, task: Task) {
	const files = task.tests.map((path, i) => {
		const hidden = path.replace(/([^/]+)$/, "hidden-$1")
		let text = readFileSync(join(SOURCE, path), "utf8")
		if (i === 0 && task.extra) {
			if (!text.includes(task.extra.anchor)) throw new Error(`${task.id}: no anchor for the extra checks`)
			text = text.replace(task.extra.anchor, () => task.extra?.anchor + task.extra?.text)
		}
		mkdirSync(dirname(join(dir, hidden)), { recursive: true })
		writeFileSync(join(dir, hidden), text)
		return hidden
	})
	const report = join(dir, "report.json")
	const run = Bun.spawn(
		[process.execPath, "--bun", join(LAB, "node_modules/.bin/vitest"), "run", "--reporter=json", `--outputFile=${report}`, "--testTimeout=5000", ...files],
		{ cwd: dir, stdout: "pipe", stderr: "pipe", timeout: 120_000 },
	)
	const output = (await Promise.all([new Response(run.stdout).text(), new Response(run.stderr).text()])).join("")
	await run.exited
	const pass = new Set<string>()
	const fail = new Map<string, string>()
	const results = existsSync(report) ? JSON.parse(readFileSync(report, "utf8")).testResults : []
	for (const file of results)
		for (const test of file.assertionResults)
			if (test.status === "passed") pass.add(test.fullName)
			else fail.set(test.fullName, String(test.failureMessages?.[0] ?? test.status).slice(0, 300))
	for (const path of [report, ...files.map((f) => join(dir, f))]) rmSync(path, { force: true })

	return { pass, fail, output }
}
