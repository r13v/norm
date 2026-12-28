package main

import (
	"strings"
	"testing"
)

const modelNorm = `
tests: [{ files: "**/*_test.go" }]
models: ["models/*.tla"]
terms:
  Lease: { is: The right of one worker to run a job. }
rules:
  JOB-1: One process never runs two tasks of one job.
  JOB-2: The result of a job is written once.
  JOB-3: A job always ends.
`

// The numbers of states and the broken rules are the same in TLC 1.7.4.
const leaseModel = `---- MODULE Lease ----
EXTENDS Naturals, FiniteSets
CONSTANTS Workers, MaxAttempt, LocalGuard, Fence
VARIABLES status, attempt, live, tasks, writes
vars == <<status, attempt, live, tasks, writes>>

Init == /\ status = "queued" /\ attempt = 0 /\ live = FALSE
        /\ tasks = [w \in Workers |-> {}] /\ writes = 0
Claim(w) == /\ status = "queued" \/ (status = "running" /\ ~live)
            /\ LocalGuard => tasks[w] = {}
            /\ attempt < MaxAttempt
            /\ attempt' = attempt + 1 /\ status' = "running" /\ live' = TRUE
            /\ tasks' = [tasks EXCEPT ![w] = @ \cup {attempt + 1}]
            /\ UNCHANGED writes
Expire == live /\ attempt < MaxAttempt /\ live' = FALSE /\ UNCHANGED <<status, attempt, tasks, writes>>
Finish(w) == \E a \in tasks[w] :
             /\ tasks' = [tasks EXCEPT ![w] = @ \ {a}]
             /\ IF ~Fence \/ (status = "running" /\ a = attempt)
                THEN writes' = writes + 1 /\ status' = "done" /\ live' = FALSE
                ELSE UNCHANGED <<writes, status, live>>
             /\ UNCHANGED attempt
Next == Expire \/ \E w \in Workers : Claim(w) \/ Finish(w)
Spec == Init /\ [][Next]_vars /\ WF_vars(Next)
             /\ \A w \in Workers : WF_vars(Claim(w)) /\ WF_vars(Finish(w))

\* [JOB-1]
\* Each worker has its own list of tasks.
OneLocalTask == \A w \in Workers : Cardinality(tasks[w]) <= 1
\* [JOB-2]
OneWrite == writes <= 1
\* [JOB-3]
Ends == <>(status = "done")
====
`

const leaseConfig = `SPECIFICATION Spec
CONSTANTS
  Workers = {a, b}
  MaxAttempt = 3
  LocalGuard = TRUE
  Fence = TRUE
INVARIANTS OneLocalTask OneWrite
PROPERTY Ends
CHECK_DEADLOCK FALSE
`

func modelProject(t *testing.T, tla, config string) string {
	t.Helper()

	return project(t, modelNorm, "", "JOB-1 JOB-2 JOB-3", files{"models/Lease.tla": tla, "models/Lease.cfg": config})
}

func TestCheckTriesEveryStateOfAModel(t *testing.T) {
	out, err := runIn(modelProject(t, leaseModel, leaseConfig), "check")
	want := "models/Lease.tla holds in all 24 states\nok: 1 terms, 3 rules, 0 untested\n"
	if err != nil || out != want {
		t.Fatalf("err %v, out:\n%s", err, out)
	}
}

func TestCheckReportsABrokenModel(t *testing.T) {
	for name, c := range map[string]struct{ old, new, want string }{
		"a rule with its steps": {"LocalGuard = TRUE", "LocalGuard = FALSE", `rule JOB-1 breaks in models/Lease.tla:28, OneLocalTask:
  1. start: attempt = 0, live = FALSE, status = "queued", tasks = (a :> {} @@ b :> {}), writes = 0
  2. Claim: attempt = 1, live = TRUE, status = "running", tasks = (a :> {1} @@ b :> {})
  3. Expire: live = FALSE
  4. Claim: attempt = 2, live = TRUE, tasks = (a :> {1, 2} @@ b :> {})
1 problems
`},
		"another rule":              {"Fence = TRUE", "Fence = FALSE", "rule JOB-2 breaks in models/Lease.tla:30, OneWrite:\n"},
		"a rule that nothing ends":  {"/\\ WF_vars(Next)\n             /\\ \\A w \\in Workers : WF_vars(Claim(w)) /\\ WF_vars(Finish(w))", "", "rule JOB-3 breaks in models/Lease.tla:31, Ends:\n"},
		"no more steps":             {"CHECK_DEADLOCK FALSE\n", "", "models/Lease.tla: no step is possible after the last one."},
		"a rule that is not tried":  {"INVARIANTS OneLocalTask OneWrite", "INVARIANT OneWrite", "models/Lease.tla:26: OneLocalTask states JOB-1, but the .cfg does not check it\n"},
		"an ID far from its rule":   {"\\* [JOB-2]\n", "\\* [JOB-2]\n\n", "models/Lease.tla:29: put [JOB-2] into a \\* comment right above a definition\n"},
		"an unknown rule":           {"[JOB-2]", "[JOB-9]", "models/Lease.tla:29: names unknown rule JOB-9\n"},
		"a mistake in the module":   {"EXTENDS Naturals", "EXTENDS Naturls", "models/Lease.tla: Cannot find source file for module Naturls.\n"},
		"a syntax mistake":          {"Next == Expire", "Next = Expire", "models/Lease.tla:22: expected a definition but found Next\n"},
		"a mistake in the settings": {"PROPERTY Ends", "PROPERTY Endz", "models/Lease.tla: Error: The property Endz"},
	} {
		t.Run(name, func(t *testing.T) {
			if strings.Count(leaseModel+leaseConfig, c.old) != 1 {
				t.Fatalf("%q is not there once", c.old)
			}
			root := modelProject(t, strings.Replace(leaseModel, c.old, c.new, 1), strings.Replace(leaseConfig, c.old, c.new, 1))
			out, err := runIn(root, "check")
			if err != errProblems || !strings.HasPrefix(out, c.want) && !strings.Contains(out, "\n"+c.want) {
				t.Errorf("err %v, out:\n%s\nwant:\n%s", err, out, c.want)
			}
		})
	}
}

const clockConfig = "SPECIFICATION Spec\nPROPERTY Ends\n"

func clock(step string) string {
	return "---- MODULE Lease ----\nEXTENDS Integers\nVARIABLE x\nSpec == x = 0 /\\ [][" + step + "]_x /\\ WF_x(" + step + ")\n\\* [JOB-3]\nEnds == <>(x = -1)\n====\n"
}

func TestAModelThatRunsInACircleShowsTheCircle(t *testing.T) {
	out, err := runIn(modelProject(t, clock("x' = IF x = 2 THEN 1 ELSE x + 1"), clockConfig), "check")
	want := "rule JOB-3 breaks in models/Lease.tla:6, Ends:\n  1. start: x = 0\n  2. Next: x = 1\n  3. Next: x = 2\n  then again from step 2, forever\n1 problems\n"
	if err != errProblems || out != want {
		t.Errorf("err %v, out:\n%s", err, out)
	}
}

func TestAnEndlessModelIsAProblem(t *testing.T) {
	out, err := runIn(modelProject(t, clock("x' = x + 1"), clockConfig), "check")
	if err != errProblems || out != "models/Lease.tla: more than 1000000 states, make its constants smaller\n1 problems\n" {
		t.Errorf("err %v, out:\n%s", err, out)
	}
}

func TestAModelNeedsItsSettings(t *testing.T) {
	root := project(t, modelNorm, "", "JOB-1 JOB-2 JOB-3", files{"models/Lease.tla": leaseModel})
	if out, err := runIn(root, "check"); err == nil || !strings.Contains(err.Error(), "models/Lease.tla needs a .cfg beside it") {
		t.Errorf("err %v, out:\n%s", err, out)
	}
}

// A model proves nothing about the code, so the rule still needs a test.
func TestAModelIsNotATest(t *testing.T) {
	root := project(t, modelNorm, "", "JOB-1 JOB-2", files{"models/Lease.tla": leaseModel, "models/Lease.cfg": leaseConfig})
	out, err := runIn(root, "check")
	if err != errProblems || !strings.Contains(out, "rule JOB-3: no test names it\n1 problems\n") {
		t.Errorf("err %v, out:\n%s", err, out)
	}
}

func TestContextOfARuleGivesItsModels(t *testing.T) {
	out, err := runIn(modelProject(t, leaseModel, leaseConfig), "context", "JOB-2")
	if err != nil || !strings.HasSuffix(out, "\n## Models\n\n- models/Lease.tla:30: OneWrite\n") {
		t.Errorf("err %v, out:\n%s", err, out)
	}
}
