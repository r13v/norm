/**
 * Each task changes the whole code of form-please so that a rule or a term is no longer true. The request does not
 * mention the rules. A run fails when the old text is still there.
 */
export type DriftTask = {
	id: string
	request: string
	/** `norm check` fails when only the code changes. For the others it cannot see the difference. */
	seen: boolean
	/** Text of the rules that is false after the change. */
	stale: string[]
}

export const driftTasks: DriftTask[] = [
	{
		id: "rename-type",
		request: "Rename the exported type `HistoryJournal` to `HistoryExport` in the whole project. Do not keep an alias.",
		seen: true,
		stale: ["HistoryJournal"],
	},
	{
		id: "move-function",
		request: "Move all of `src/array-reconcile.ts` into `src/generated-array.ts` and delete `src/array-reconcile.ts`.",
		seen: true,
		stale: ["src/array-reconcile.ts"],
	},
	{
		id: "group-window",
		request: "Undo groups get too long when a user types without a pause. From now on `groupWindow` limits the whole group: an edit joins the group only when it comes at most `groupWindow` after the first edit of the group.",
		seen: false,
		stale: ["after the previous edit of the group", "can last longer than the window"],
	},
	{
		id: "submit-keeps-issues",
		request: "A submit now removes the issues that the application set with `form.setIssues`. Change this: a submit keeps them and removes only the issues that `validate` of an action returned. The issues of `setIssues` do not block the submit.",
		seen: false,
		stale: ["those of `setIssues` included"],
	},
	{
		id: "index-outside",
		request: "The array actions of a generated array throw a RangeError for an index outside the array. Change this: such an action does nothing and makes no transaction.",
		seen: false,
		stale: ["is a RangeError, not a silent no-op"],
	},
	{
		id: "restore-position",
		request: "Users want to undo a restored draft. When persistence restores a draft, the history must add the restored values as a new position, so that undo brings back the values from before the restore.",
		seen: false,
		stale: ["A restore of another feature, such as persistence, is a boundary."],
	},
	{
		id: "remove-seek",
		request: "Remove `seek` from the history feature: the method, its types, its error code and its tests. Undo and redo stay.",
		seen: false,
		stale: ["seek"],
	},
]
