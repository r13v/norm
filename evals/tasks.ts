/**
 * Each task cuts a function out of form-please (`stub`) and asks an agent to write it again. The request does
 * not name the rule. `naive` is the function without the rule: it proves that the checks see the difference.
 */
export type Edit = {
	from: string
	/** The end of the replaced text, exclusive. Without it only `from` is replaced. */
	until?: string
	to: string
	/** Another file than the one of the task. */
	file?: string
}
export type Task = {
	id: string
	rules: string[]
	file: string
	request: string
	/** Tests of form-please that hold the checks. The agent does not get them. */
	tests: string[]
	/** More checks, added to the first test file after its line `anchor`. */
	extra?: { anchor: string; text: string }
	/** Comments and names that would tell the rule. */
	scrub?: Edit[]
	stub: Edit[]
	naive: Edit[]
	/** Checks of the rule that `naive` passes, because there is more than one way to break it. */
	also?: string[]
}

const history = "src/history/history.ts"
const persistence = "src/persistence/persistence.ts"
const todo = `throw new Error("Not implemented")`

export const tasks: Task[] = [
	{
		id: "history-core",
		rules: ["HIS-4"],
		file: history,
		request:
			"Undo and redo do not work: in `src/history/history.ts` the methods `#recordManagedUpdate`, `#navigate` and `#seek` are not implemented. Write them. A managed update adds an entry, and consecutive control edits of one path within `groupWindow` share one; `Date.now()` gives the time. `limit` bounds the entries. `#seek` with a number that is not an integer throws FP401 \"History seek index must be an integer\", and an index without an entry is \"unavailable\".",
		tests: ["src/history/history.test.ts"],
		stub: [
			{
				from: "\t\t// Another feature's restore acts like initial values, so undo cannot pass it.\n",
				until: "\t\tthis.#recordManagedUpdate(transaction)\n",
				to: "",
			},
			{
				from: "\t#recordManagedUpdate(transaction: ValueTransaction<Input, Context>): void {\n",
				until: "\tasync #restore(\n",
				to: `\t#recordManagedUpdate(_transaction: ValueTransaction<Input, Context>): void {\n\t\t${todo}\n\t}\n\n\tasync #navigate(\n\t\t_offset: -1 | 1,\n\t\t_action: "undo" | "redo",\n\t): Promise<HistoryOperationResult> {\n\t\t${todo}\n\t}\n\n\tasync #seek(_index: number): Promise<HistoryOperationResult> {\n\t\t${todo}\n\t}\n\n`,
			},
			{ from: "\t\tconst retained = this.#entries[this.#cursor]\n\t\treturn Object.freeze({\n", to: "\t\treturn Object.freeze({\n" },
			{ from: "\t\t\tdiverged:\n", until: "\t\t\tgroupWindow: this.#groupWindow,\n", to: "" },
			{ from: "\t#clear(): void {\n\t\tthis.#adoptLiveBoundary()\n", to: "\t#clear(): void {\n" },
			{ from: "\t#export(): HistoryJournal<Input> {\n\t\tthis.#adoptLiveBoundary()\n", to: "\t#export(): HistoryJournal<Input> {\n" },
			{ from: "\t\tthis.#adoptLiveBoundary()\n\t\tthis.#activeGroup = undefined\n\t\tconst normalized", to: "\t\tthis.#activeGroup = undefined\n\t\tconst normalized" },
			{ from: "\t#adoptLiveBoundary(): void {\n", until: "\t#truncateRedo(): void {\n", to: "" },
		],
		naive: [
			{ from: "\t\tif (retained !== undefined && areFormValuesEqual(retained, values)) return\n", to: "\t\tif (retained !== undefined) return\n" },
		],
	},
	{
		id: "history-changed",
		rules: ["HIS-6", "HIS-7"],
		file: history,
		request:
			"`#finishRestore` in `src/history/history.ts` is not implemented, so undo, redo, seek and import never report a result. Write it. It gets the committed transaction of the operation in `#pendingRestore`, moves the history to the target (an import also takes over the entries of its journal) and sets `outcome`: \"applied\", or \"transformed\" when middleware changed the values.",
		tests: ["src/history/history.test.ts", "src/history/history-react.test.tsx"],
		stub: [
			{
				from: "\t#finishRestore(transaction: ValueTransaction<Input, Context>): void {\n",
				until: "\t#clear(): void {\n",
				to: `\t#finishRestore(_transaction: ValueTransaction<Input, Context>): void {\n\t\t${todo}\n\t}\n\n`,
			},
		],
		naive: [
			{
				from: "\t\t// Values equal to the previous values add no position, as for an update.\n",
				until: "\t}\n\n\t#clear(): void {\n",
				to: "\t\tthis.#cursor = pending.targetIndex\n\t\tthis.#entries[this.#cursor] = cloneFormValue(transaction.nextValues as Input)\n\t\tthis.#updateSnapshot()\n",
			},
		],
	},
	{
		id: "persistence-start",
		also: ["starts without writing a baseline that reset replaced"],
		rules: ["PER-4", "PER-5", "PER-6"],
		file: persistence,
		request:
			"`start()` of the persistence handle is not implemented (`#start` in `src/persistence/persistence.ts`). Write it: it turns the autosave on without loading the stored draft. It throws FP526 \"Persistence cannot start while restore is running\" while a restore runs and does nothing when persistence is already active.",
		tests: ["src/persistence/persistence.test.ts", "src/persistence/persistence-react.test.tsx"],
		extra: {
			anchor: 'describe("form persistence middleware", () => {\n',
			text: `	it("saves at once when it starts after a failed restore", async () => {
		const storage = createMemoryStorage()
		storage.load.mockRejectedValueOnce(new Error("load unavailable"))
		const harness = createHarness({ saveDelay: 10_000, storage })
		await expect(harness.persistence.restore()).rejects.toThrow("load unavailable")
		harness.persistence.start()
		await vi.waitFor(() => expect(storage.save).toHaveBeenCalledOnce())
	})

`,
		},
		scrub: [{ from: "\t/** The current default-value baseline: reset(nextInput) replaces it. */\n", to: "" }],
		stub: [
			{ from: "\t#start(): void {\n", until: "\tasync #flush(): Promise<void> {\n", to: `\t#start(): void {\n\t\t${todo}\n\t}\n\n` },
		],
		naive: [
			{
				from: "\t\tif (saveCurrent) this.#schedule(0, true)\n",
				until: "\t}\n\n\tasync #flush(): Promise<void> {\n",
				to: "\t\tvoid saveCurrent\n\t\tthis.#suppressedRevision = this.#revision\n",
			},
		],
	},
	{
		id: "persistence-unmount",
		also: ["saves the last observed input when a scheduled save outlives the last hook"],
		rules: ["PER-2", "PER-3"],
		file: persistence,
		request:
			"`usePersistence` never observes the form: `#retainHook` in `src/persistence/persistence.ts` is not implemented. Write it: it starts the observation of the form values and returns a function that the hook calls on unmount. The observation must stop when no hook is mounted any more.",
		tests: ["src/persistence/persistence-react.test.tsx"],
		stub: [
			{ from: "\t#retainHook(): () => void {\n", until: "\t#observeValues(values: Input): void {\n", to: `\t#retainHook(): () => void {\n\t\t${todo}\n\t}\n\n` },
		],
		naive: [
			{ from: "\t\t// A pending restore needs live edits to detect a conflict.\n", until: "\t\tthis.#unsubscribe?.()\n", to: "" },
		],
	},
	{
		id: "persistence-clear",
		also: ["writes nothing after a clear that a scheduled save preceded"],
		rules: ["PER-9", "PER-10"],
		file: persistence,
		request:
			"`clear()` of the persistence handle is not implemented (`#clear` in `src/persistence/persistence.ts`). Write it: it removes the stored draft through the adapter, in the queue of the saves, and shows the state of the work in `save` of the snapshot. It throws FP528 \"Persistence clear cannot run while restore is running\" while a restore runs. A failure of the adapter goes to `onError`, to the snapshot and to the caller.",
		tests: ["src/persistence/persistence.test.ts"],
		extra: {
			anchor: 'describe("form persistence middleware", () => {\n',
			text: `	it("clears after a failed restore and becomes idle", async () => {
		const storage = createMemoryStorage()
		storage.load.mockRejectedValueOnce(new Error("load unavailable"))
		const harness = createHarness({ storage })
		await expect(harness.persistence.restore()).rejects.toThrow("load unavailable")
		await harness.persistence.clear()
		expect(storage.remove).toHaveBeenCalledWith("profile")
		expect(harness.persistence.getSnapshot()).toEqual({ phase: "idle", save: { status: "idle" } })
	})

	it("writes nothing after a clear that a scheduled save preceded", async () => {
		const storage = createMemoryStorage()
		const harness = createHarness({ saveDelay: 20, storage })
		harness.persistence.start()
		harness.setRawValues({ items: [], name: "Typed" })
		await harness.persistence.clear()
		await new Promise((resolve) => setTimeout(resolve, 80))
		expect(storage.save).not.toHaveBeenCalled()
		expect(harness.persistence.getSnapshot()).toEqual({ phase: "active", save: { status: "idle" } })
	})

`,
		},
		stub: [
			{ from: "\tasync #clear(): Promise<void> {\n", until: "\t#schedule(delay = this.#options.saveDelay, force = false): void {\n", to: `\tasync #clear(): Promise<void> {\n\t\t${todo}\n\t}\n\n` },
		],
		naive: [
			{ from: '\t\tif (this.#snapshot.phase === "failed") {\n\t\t\tthis.#setSnapshot(Object.freeze({ phase: "idle", save: idleSave }))\n\t\t}\n', to: "" },
		],
	},
	{
		id: "issues-follow-rows",
		rules: ["ISS-3", "ISS-4"],
		file: "src/form-issues.ts",
		request:
			"After an add, move, remove or reconcile of array rows, the issues of `setIssues` stay at the old index: `remapArray` in `src/form-issues.ts` only calls `apply`. Write it: the issues of a row move with it, and the issues of a removed row go away. `indexes` maps the old index of each kept row to the new one.",
		tests: ["src/array-reconcile.test.tsx"],
		scrub: [
			{
				from: "\t/**\n\t * Moves issues of array rows to new indexes, removing unmapped rows, and\n\t * keeps them while `apply` moves the row values.\n\t */\n",
				to: "\t/** Moves the issues of array rows. `apply` moves the row values. */\n",
			},
		],
		stub: [
			{ from: "\t\tremapArray(arrayPath, indexes, apply) {\n", until: "\t\tforget() {\n", to: "\t\tremapArray(_arrayPath, _indexes, apply) {\n\t\t\tapply()\n\t\t},\n" },
			{ from: "\tlet remapping = false\n", to: "" },
			{ from: "\t\t\tif (remapping) return\n", to: "" },
		],
		naive: [
			{ from: "\t\t\t// Issues of the array and its ancestors stay with the reordered array.\n", to: "" },
			{ from: "\t\t\tstored = stored.map((entry) => {\n", until: "\t\t\tconst next = stored.filter((entry) => isCurrent(entry, values))\n\t\t\tif (next.length !== stored.length) commit(next)\n\t\t},\n\t\tforget() {\n", to: "" },
		],
	},
	{
		id: "focus-first-issue",
		rules: ["FOC-1", "FOC-2"],
		file: "src/form-focus.ts",
		request:
			"After an invalid submit nothing takes the focus: `focusIssue` in `src/form-focus.ts` is not implemented. Write it. `target` is the path of a field, or `true` for the first field with an issue in registration order. Without such a field the focus goes to `errorSummaryRef`. Move the focus in a `setTimeout`, after React has rendered, and publish the result with `publishFocusDiagnostic`.",
		tests: ["src/form-focus.test.tsx", "src/form-submit-actions.test.tsx"],
		scrub: [
			{ from: "/** Focuses an issue field after render, or the error summary when it is unavailable. */\n", to: "/** Moves the focus to an issue after render. */\n" },
			{ file: "src/form-runtime.ts", from: "\t/** The first summary issue used as a focus fallback. */\n", to: "\t/** The first issue of the mounted error summary. */\n" },
			{ file: "src/form-submission.ts", from: "\t/** Focuses an issue field after render, or the error summary. */\n", to: "\t/** Moves the focus to an issue after render. */\n" },
		],
		stub: [
			{ from: "\tsetTimeout(() => {\n", until: "}\n\n/** Focuses one registered field", to: `\tvoid [form, target]\n\t${todo}\n` },
		],
		naive: [
			{
				from: "\t\t// The first invalid mounted field, in RHF registration order; an array\n",
				until: "\t\tconst summary = form.errorSummaryRef.current\n",
				to: `		const { _fields, _names } = form.api.control
		const paths =
			target === true
				? [..._names.mount].filter((name) => {
						const field: Partial<Field> | undefined = get(_fields, name)
						return field?._f?.mount === true && hasFieldError(errors, name)
					})
				: [target]
		for (const path of paths) {
			if (!focusField(form, path)) continue
			publishFocusDiagnostic(form, "field", path)
			return
		}
`,
			},
		],
	},
	{
		id: "options-reload",
		rules: ["OPT-2", "OPT-3"],
		file: "src/use-field-options.ts",
		request:
			"Options of a field do not react to the form: when a value or a context entry that the resolver read changes, such as the country of a city field, `useFieldOptions` in `src/use-field-options.ts` keeps the old result and does not ask the resolver again. Write it. `fieldOptionsInputsChanged` tells whether the inputs of a run changed; the inputs can also change while the request runs.",
		tests: ["src/use-field-options.test.tsx"],
		scrub: [
			{
				file: "src/create-form-kit.test.tsx",
				from: "\tit(\"does not pair a new value with the options of the previous context\"",
				until: "\tit(\"keeps one binding while generated UI",
				to: "",
			},
		],
		stub: [
			{ from: "/** Options together with the resolver inputs that produced them. */\n", until: "type ContractFailure = {\n", to: "" },
			{ from: "\tfieldOptionsInputsChanged,\n} from", to: "} from" },
			{ from: "useState(emptyResolvedOptions)", to: "useState(emptyFieldOptions)" },
			{ from: "\tconst [revision, setRevision] = useState(0)\n", to: "" },
			{ from: "\tconst latestRef = useRef({ context, values })\n", until: "\t// biome-ignore lint/correctness/useExhaustiveDependencies", to: "" },
			{ from: "context and values are intentionally filtered through tracked property reads before revision changes.", to: "a change of context and values does not start a request." },
			{ from: "\t\tsetResolved(emptyResolvedOptions)\n\t\tsetContractFailure(undefined)\n\t\tconst controller", to: "\t\tsetResolved(emptyFieldOptions)\n\t\tsetContractFailure(undefined)\n\t\tconst controller" },
			{ from: "\t\tconst reloadIfInputsChanged = (): boolean => {\n", until: "\t\tconst load = async (): Promise<void> => {\n", to: "" },
			{ from: "\t\t\t\tif (reloadIfInputsChanged()) return\n\t\t\t\tsetResolved({ dependencies: active.dependencies, options })\n", to: "\t\t\t\tsetResolved(options)\n" },
			{ from: "\t\t\t\tif (reloadIfInputsChanged()) return\n\t\t\t\tsetResolved(emptyResolvedOptions)\n", to: "\t\t\t\tsetResolved(emptyFieldOptions)\n" },
			{ from: "[diagnosticPath, diagnosticTarget, revision, source]", to: "[diagnosticPath, diagnosticTarget, source]" },
			{ from: "\t\t!contractFailure.active.stale &&\n\t\t!fieldOptionsInputsChanged(\n\t\t\tcontractFailure.active.dependencies,\n\t\t\tvalues,\n\t\t\tcontext,\n\t\t)\n", to: "\t\t!contractFailure.active.stale\n" },
			{ from: "\t// Options never render beside inputs other than the ones that produced\n", until: "}\n\n/** Completes one observable", to: "\treturn resolved\n" },
		],
		naive: [
			{ from: "\t\tactive.controller.abort()\n\t\tsetResolved(emptyResolvedOptions)\n", to: "\t\tactive.controller.abort()\n" },
			{ from: "\t\tsetResolved(emptyResolvedOptions)\n\t\tsetContractFailure(undefined)\n\t\tconst controller", to: "\t\tsetContractFailure(undefined)\n\t\tconst controller" },
			{ from: "\t// Options never render beside inputs other than the ones that produced\n", until: "}\n\n/** Completes one observable", to: "\treturn resolved.options\n" },
		],
	},
	{
		id: "after-update",
		rules: ["UPD-6", "UPD-7"],
		file: "src/value-middleware.ts",
		request:
			"The hook `afterUpdate` of a form definition is never called. Call it in `dispatch` of `src/value-middleware.ts` with the committed transaction of each managed update. Publish the phase `after-update` to the trace: `success`, `failed` with the error, or `skipped` without a commit. `assertSynchronousHookResult` rejects a hook that returns a promise.",
		tests: ["src/value-middleware.test.ts"],
		scrub: [
			{ file: "src/types.ts", from: "\t/** Observes the final transaction after commit and middleware unwind. */\n", to: "\t/** Observes the final transaction. */\n" },
			{ from: "/** Preserves both failures when committed middleware and afterUpdate throw. */\n", until: "/** Creates a consistent immutable-view transaction", to: "" },
			{ file: "src/error-codes.ts", from: '\tFP323: "failed-after-commit",\n', to: "" },
		],
		stub: [
			{
				from: "\t\t\tlet result: unknown\n",
				until: "\t\t} catch (error) {\n\t\t\ttrace?.end(\"failed\", { error })\n",
				to: `\t\t\tconst result = pipeline(effectiveTransaction)
			const committed = activeDispatch.committed
			trace?.end(committed === undefined ? "cancelled" : "committed", {
				result,
			})
			trace?.settle(result)

			return committed === undefined
				? { committed: false, result }
				: { committed: true, transaction: committed, result }
`,
			},
		],
		naive: [
			{ from: "\t\t\ttry {\n\t\t\t\tresult = pipeline(effectiveTransaction)\n", until: "\n\t\t\tconst committed = activeDispatch.committed\n", to: "\t\t\tresult = pipeline(effectiveTransaction)\n" },
			{ from: "\t\t\tlet pipelineError: unknown\n\t\t\tlet pipelineFailed = false\n", to: "" },
			{ from: "\t\t\tif (pipelineFailed) {\n", until: "\t\t\t// afterUpdate runs only after a commit", to: "" },
			{ from: "\t\t\tif (!isPromiseLike(result)) {\n", until: "\t\t} catch (error) {\n\t\t\ttrace?.end(\"failed\", { error })\n", to: "\t\t\ttrace?.end(\"failed\", { error: afterError })\n\t\t\tthrow afterError\n" },
		],
	},
]
