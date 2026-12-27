import { driftTasks } from "./drift-tasks.ts"
import base from "./promptfooconfig.ts"

export default {
	...base,
	description: "Do the rules stay true when an agent changes the code?",
	providers: base.providers.filter((p) => p.label !== "none"),
	defaultTest: {
		assert: [
			{ type: "javascript", metric: "fresh", value: "file://drift-check.ts:fresh" },
			{ type: "javascript", metric: "works", value: "file://drift-check.ts:works" },
		],
	},
	tests: driftTasks.map(({ id, request }) => ({ description: id, vars: { task: id, request } })),
}
