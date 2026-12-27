/**
 * Makes one repository for each task and arm in `.work/fixtures`; promptfoo clones it for each run.
 *   none: the code without any document that states a rule
 *   md:   the same, with the rules and terms in `docs/rules/*.md`
 *   norm: the same rules and terms in `norm.yaml` and `norm/*.yaml`
 */
import { $, YAML } from "bun"
import { cpSync, existsSync, mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs"
import { join } from "node:path"
import { driftTasks } from "./drift-tasks.ts"
import { ARMS, apply, checkout, fixture, LAB, SOURCE, WORK } from "./lab.ts"
import { tasks } from "./tasks.ts"

const REPO = "https://github.com/r13v/form-please"
const COMMIT = "aa2dfdd"
const NORM = join(import.meta.dirname, "norm")

/** The file whose tests name the rules of a prefix. */
const homes: Record<string, string> = {
	UPD: "src/value-middleware.ts",
	VAL: "src/managed-commit.ts",
	HID: "src/definition.ts",
	ARR: "src/array-reconcile.ts",
	ISS: "src/form-issues.ts",
	FOC: "src/form-focus.ts",
	SUB: "src/form-submission.ts",
	HIS: "src/history/history.ts",
	PER: "src/persistence/persistence.ts",
	DEF: "src/form-runtime.ts",
	OPT: "src/use-field-options.ts",
}

type Topic = {
	is: string
	terms: Record<string, { is: string; avoid?: string[]; code?: string[] }>
	rules: Record<string, string>
}

const readme = `# Form, Please

A React library that builds forms from a Standard Schema and a typed UI definition. React Hook Form owns the state.
`
const agents = `# Instructions for coding agents

- Run tests with \`bun --bun run test <files>\`, check types with \`bun --bun run typecheck\`. There is no Node.js.
- Change only what the task needs.
`
const told: Record<(typeof ARMS)[number], string> = {
	none: "",
	md: "\nThe rules and terms of this project are in `docs/rules/*.md`, one file for each topic. Before you change a file, read the rules about it. Tests name a rule by its ID.\n",
	// The text that the skill of norm recommends.
	norm: "\nThe rules and terms of this project are in `norm.yaml`. Before you change a file, run `norm context <file>`. After the change, run `norm check`. For more instructions, run `norm skill`.\n",
}

function markdown(name: string, topic: Topic) {
	const terms = Object.entries(topic.terms).map(
		([term, t]) => `- **${term}**: ${t.is}${t.avoid ? ` Not: ${t.avoid.join(", ")}.` : ""}${t.code ? ` Code: ${t.code.map((c) => `\`${c}\``).join(", ")}.` : ""}`,
	)
	const rules = Object.entries(topic.rules).map(([id, text]) => `- ${id}. ${text}`)
	return `# ${name}\n\n${topic.is}\n\n## Terms\n\n${terms.join("\n")}\n\n## Rules\n\n${rules.join("\n")}\n`
}

if (!existsSync(SOURCE)) {
	await $`git clone -q ${REPO} ${SOURCE}`
	await $`git checkout -q ${COMMIT}`.cwd(SOURCE)
}
if (!existsSync(join(LAB, "node_modules"))) {
	mkdirSync(LAB, { recursive: true })
	for (const file of ["package.json", "package-lock.json"]) cpSync(join(SOURCE, file), join(LAB, file))
	await $`bun install --ignore-scripts`.cwd(LAB).quiet()
}
const norm = join(WORK, "bin/norm")
await $`go build -o ${norm} .`.cwd(join(import.meta.dirname, ".."))

const topics = readdirSync(join(NORM, "norm")).map((file): [string, Topic] => [
	file.replace(".yaml", ""),
	YAML.parse(readFileSync(join(NORM, "norm", file), "utf8")) as Topic,
])
const ids = topics.flatMap(([, topic]) => Object.keys(topic.rules))
rmSync(join(WORK, "fixtures"), { recursive: true, force: true })
async function build(id: string, arm: (typeof ARMS)[number], options: { cut?: (dir: string) => void; remove: string[]; told?: string; shows?: { file: string; rules: string[] } }) {
	const dir = fixture(id, arm)
	checkout(dir)
	options.cut?.(dir)
	// Three tests that fail under Bun, and the tests that restate the rules in other words.
	for (const path of new Bun.Glob("src/**/*.{oracle.tsx,bench.ts}").scanSync(dir)) rmSync(join(dir, path))
	for (const path of [...options.remove, "src/array-reconcile.test.tsx", "src/feature-composition.test.tsx"])
		rmSync(join(dir, path), { force: true })
	writeFileSync(join(dir, "README.md"), readme)
	writeFileSync(join(dir, "AGENTS.md"), agents + told[arm] + (options.told ?? ""))
	writeFileSync(join(dir, "CLAUDE.md"), "@AGENTS.md\n")
	writeFileSync(join(dir, ".gitignore"), "node_modules/\n")
	writeFileSync(join(dir, "package.json"), `${JSON.stringify({ name: "form-please", type: "module", sideEffects: ["**/*.css"], scripts: { test: "vitest run", typecheck: "tsc -p tsconfig.json" } }, null, "\t")}\n`)
	if (arm !== "none")
		for (const [prefix, file] of Object.entries(homes)) {
			const named = ids.filter((id) => id.startsWith(`${prefix}-`))
			const module = file.replace(/.*\//, "./").replace(".ts", ".js")
			writeFileSync(
				join(dir, file.replace(".ts", ".rules.test.ts")),
				`import { test } from "vitest"\nimport "${module}"\n\n${named.map((id) => `test.todo("[${id}]")\n`).join("")}`,
			)
		}
	if (arm === "md") {
		mkdirSync(join(dir, "docs/rules"), { recursive: true })
		for (const [name, topic] of topics) writeFileSync(join(dir, "docs/rules", `${name}.md`), markdown(name, topic))
	}
	if (arm === "norm") {
		cpSync(NORM, dir, { recursive: true })
		await $`${norm} check`.cwd(dir).quiet().catch((e) => {
			throw new Error(`${id}: ${e.stdout}${e.stderr}`)
		})
		if (options.shows) {
			const shown = await $`${norm} context ${options.shows.file}`.cwd(dir).text()
			for (const rule of options.shows.rules) if (!shown.includes(`- ${rule}. `)) throw new Error(`${id}: context does not show ${rule}`)
		}
	}
	await $`git init -q -b main && git add -A && git -c user.name=dev -c user.email=dev@example.com -c core.hooksPath=/dev/null commit -qm "State of main"`.cwd(dir)
}

for (const task of tasks)
	for (const arm of ARMS)
		await build(task.id, arm, {
			cut: (dir) => apply(dir, task, [...(task.scrub ?? []), ...task.stub]),
			// The checks of this task.
			remove: task.tests,
			shows: task,
		})
// The skill of norm tells an agent to update the norm. Markdown gets the same instruction, so only the check differs.
for (const task of driftTasks)
	for (const arm of ["md", "norm"] as const)
		await build(task.id, arm, { remove: [], told: arm === "md" ? "If a rule or a term changes, update its file in the same change.\n" : "" })
console.log(`${tasks.length} + ${driftTasks.length} tasks, ${ARMS.length} arms, ${ids.length} rules`)
