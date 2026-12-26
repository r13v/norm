import { execFileSync } from "node:child_process"
import { homedir } from "node:os"
import { join } from "node:path"
import { ARMS, LAB, WORK } from "./lab.ts"
import { tasks } from "./tasks.ts"

const home = homedir()
const claude = execFileSync("/usr/bin/which", ["claude"], { encoding: "utf8" }).trim()
/** Claude Code with the login of the user, closed in a sandbox: no network, no other files of the home folder. */
const agent = (arm: string) => ({
	id: "anthropic:claude-agent-sdk",
	label: arm,
	config: {
		apiKeyRequired: false,
		path_to_claude_code_executable: claude,
		working_dir: join(WORK, "fixtures", "{{task}}", arm),
		copy_working_dir: "git",
		model: process.env.EVAL_MODEL ?? "claude-opus-5-6",
		effort: process.env.EVAL_EFFORT ?? "medium",
		max_budget_usd: 3,
		setting_sources: ["project"],
		persist_session: false,
		permission_mode: "dontAsk",
		custom_allowed_tools: ["Bash", "Read", "Edit", "Write", "Glob", "Grep"],
		disallowed_tools: ["WebFetch", "WebSearch", "Agent", "Task", "AskUserQuestion", `Read(/${home}/**)`],
		sandbox: {
			enabled: true,
			failIfUnavailable: true,
			autoAllowBashIfSandboxed: true,
			allowUnsandboxedCommands: false,
			network: { allowedDomains: [], allowLocalBinding: true },
			filesystem: {
				denyRead: [home],
				allowRead: [join(WORK, "bin"), process.execPath],
				// Vitest writes its compiled config here.
				allowWrite: [join(LAB, "node_modules/.vite-temp")],
			},
		},
	},
})

export default {
	description: "Does an agent keep the rules of a project?",
	prompts: ["{{request}}\n\nDo not commit. Nobody can answer questions: decide yourself and finish. There is no network."],
	providers: ARMS.map(agent),
	defaultTest: {
		assert: [
			{ type: "javascript", metric: "done", value: "file://check.ts:done" },
			{ type: "javascript", metric: "rule", value: "file://check.ts:rule" },
		],
	},
	tests: tasks.map(({ id, request }) => ({ description: id, vars: { task: id, request } })),
}
