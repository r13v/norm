package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/goccy/go-yaml"
)

// maxStates bounds the search: a lifecycle this large describes data, not a life.
const maxStates = 10_000

// Lifecycle says how a small set of variables changes. Norm tries every order of its events.
type Lifecycle struct {
	// Start gives each variable its first value; several values make several start states.
	Start Condition `yaml:"start"`
	// Events maps an event to its cases. The first case that fits applies; when none fits, the
	// event changes nothing.
	Events map[string][]Case `yaml:"events"`
	// End fits the states where a life may stop. With it, every reachable state needs a way to one.
	End Condition `yaml:"end"`
	// Replay is the test file that replays the transitions against the code, as a path from the
	// project root. Untested is the reason why there is none.
	Replay   string `yaml:"replay"`
	Untested string `yaml:"untested"`
}

type Case struct {
	When Condition `yaml:"when"`
	Set  State     `yaml:"set"`
}

// State gives each variable one value.
type State map[string]string

// Condition gives each variable the values that fit. It holds when every variable fits.
type Condition map[string]Values

// Values is one value or a list in YAML.
type Values []string

func (v *Values) UnmarshalYAML(data []byte) error {
	var raw any
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return err
	}
	many, isList := raw.([]any)
	if !isList {
		many = []any{raw}
	}

	*v = Values{}
	for _, one := range many {
		text, err := valueText(one)
		if err != nil {
			return err
		}
		*v = append(*v, text)
	}

	return nil
}

func (s *State) UnmarshalYAML(data []byte) error {
	var raw map[string]any
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return err
	}

	*s = State{}
	for name, value := range raw {
		text, err := valueText(value)
		if err != nil {
			return err
		}
		(*s)[name] = text
	}

	return nil
}

// valueText accepts only text: YAML reads 1.1 and 1.10 as one number, and two states would merge.
func valueText(value any) (string, error) {
	if text, ok := value.(string); ok {
		return text, nil
	}

	return "", fmt.Errorf("value %v is not text, put it in quotes", value)
}

func (c Condition) holds(s State) bool {
	for name, values := range c {
		if !slices.Contains(values, s[name]) {
			return false
		}
	}

	return true
}

func (c Condition) String() string {
	var parts []string
	for _, name := range sortedKeys(c) {
		parts = append(parts, name+" is "+strings.Join(c[name], " or "))
	}

	return strings.Join(parts, " and ")
}

func (s State) String() string {
	var parts []string
	for _, name := range sortedKeys(s) {
		parts = append(parts, name+": "+s[name])
	}

	return strings.Join(parts, ", ")
}

// key identifies a state. JSON sorts the variables and quotes the values.
func (s State) key() string {
	data, _ := json.Marshal(s)

	return string(data)
}

// Transition is what one event does in one reachable state. To is nil when no case fits.
type Transition struct {
	From  State  `json:"from"`
	Event string `json:"event"`
	To    State  `json:"to"`
}

// life is the result of the search: the reachable states, the nearest first.
type life struct {
	states      []reached
	transitions []Transition
	// applied counts the uses of each case of an event.
	applied map[string][]int
}

// reached remembers the event and the earlier state that led to a state. A start has from -1.
type reached struct {
	state State
	event string
	from  int
}

// path tells how the search came to a state: the start, the events and the state itself.
func (f life) path(at int) string {
	steps := []string{"(" + f.states[at].state.String() + ")"}
	for ; f.states[at].from >= 0; at = f.states[at].from {
		steps = append(steps, f.states[at].event)
	}
	steps = append(steps, "("+f.states[at].state.String()+")")
	slices.Reverse(steps)

	return strings.Join(steps, " → ")
}

// checkShape finds the mistakes that make a lifecycle unusable, such as a mistyped value.
func (l Lifecycle) checkShape() []string {
	var problems []string
	report := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf(format, args...))
	}

	if len(l.Start) == 0 {
		return []string{"no start"}
	}
	if len(l.Events) == 0 {
		report("no events")
	}

	starts := 1
	for _, name := range sortedKeys(l.Start) {
		if len(l.Start[name]) == 0 || slices.Contains(l.Start[name], "") {
			report("start: %q has no value", name)
		}
		starts = min(starts*len(l.Start[name]), maxStates+1)
	}
	if starts > maxStates {
		report("more than %d start states, make it smaller", maxStates)
	}

	if l.End != nil {
		for _, p := range l.checkCondition(l.End) {
			report("end: %s", p)
		}
	}

	for _, event := range sortedKeys(l.Events) {
		if len(l.Events[event]) == 0 {
			report("event %q has no cases", event)
		}
		for i, c := range l.Events[event] {
			if len(c.Set) == 0 {
				report("event %q, case %d: sets nothing", event, i+1)
			}
			for _, name := range sortedKeys(c.Set) {
				if l.Start[name] == nil {
					report("event %q, case %d: sets %q, which has no start value", event, i+1, name)
				}
				if c.Set[name] == "" {
					report("event %q, case %d: sets %q to no value", event, i+1, name)
				}
			}
			if c.When == nil {
				continue
			}
			for _, p := range l.checkCondition(c.When) {
				report("event %q, case %d: %s", event, i+1, p)
			}
		}
	}

	return problems
}

// checkCondition finds what makes a condition meaningless. A variable can hold only a value from the
// start or from an event, so any other value is a typo.
func (l Lifecycle) checkCondition(c Condition) []string {
	if len(c) == 0 {
		return []string{"empty condition"}
	}

	var problems []string
	for _, name := range sortedKeys(c) {
		if l.Start[name] == nil {
			problems = append(problems, fmt.Sprintf("unknown variable %q", name))
			continue
		}
		if len(c[name]) == 0 {
			problems = append(problems, fmt.Sprintf("%q has no value", name))
		}
		for _, value := range c[name] {
			if !l.canHold(name, value) {
				problems = append(problems, fmt.Sprintf("%q is never %q", name, value))
			}
		}
	}

	return problems
}

func (l Lifecycle) canHold(name, value string) bool {
	if slices.Contains(l.Start[name], value) {
		return true
	}
	for _, cases := range l.Events {
		if slices.ContainsFunc(cases, func(c Case) bool { return c.Set[name] == value }) {
			return true
		}
	}

	return false
}

// explore searches breadth first, so the first path to a state is a shortest one.
func (l Lifecycle) explore() (life, error) {
	found := life{applied: map[string][]int{}}
	for event, cases := range l.Events {
		found.applied[event] = make([]int, len(cases))
	}

	seen := map[string]bool{}
	visit := func(r reached) error {
		if seen[r.state.key()] {
			return nil
		}
		if len(found.states) == maxStates {
			return fmt.Errorf("more than %d states, make it smaller", maxStates)
		}
		seen[r.state.key()] = true
		found.states = append(found.states, r)

		return nil
	}

	for _, s := range l.starts() {
		if err := visit(reached{state: s, from: -1}); err != nil {
			return life{}, err
		}
	}
	events := sortedKeys(l.Events)
	for i := 0; i < len(found.states); i++ {
		from := found.states[i].state
		for _, event := range events {
			t := Transition{From: from, Event: event}
			at := slices.IndexFunc(l.Events[event], func(c Case) bool { return c.When.holds(from) })
			if at >= 0 {
				found.applied[event][at]++
				t.To = maps.Clone(from)
				maps.Copy(t.To, l.Events[event][at].Set)
				if err := visit(reached{t.To, event, i}); err != nil {
					return life{}, err
				}
			}
			found.transitions = append(found.transitions, t)
		}
	}

	return found, nil
}

// starts combines the start values of all variables.
func (l Lifecycle) starts() []State {
	states := []State{{}}
	for _, name := range sortedKeys(l.Start) {
		var next []State
		for _, s := range states {
			for _, value := range l.Start[name] {
				with := maps.Clone(s)
				with[name] = value
				next = append(next, with)
			}
		}
		states = next
	}

	return states
}

// check returns the problems of the lifecycle itself, and the life when there is one to look at.
func (l Lifecycle) check() (life, []string) {
	if problems := l.checkShape(); len(problems) > 0 {
		return life{}, problems
	}
	found, err := l.explore()
	if err != nil {
		return life{}, []string{err.Error()}
	}

	var problems []string
	for _, event := range sortedKeys(l.Events) {
		for i, times := range found.applied[event] {
			if times == 0 {
				problems = append(problems, fmt.Sprintf("event %q, case %d never applies", event, i+1))
			}
		}
	}
	if l.End != nil {
		if at := found.noEnd(l.End); at >= 0 {
			problems = append(problems, "no way to an end from the last state of "+found.path(at))
		}
	}

	return found, problems
}

// pathTo gives a shortest path to a state that fits the condition, or "" when none is reachable.
func (f life) pathTo(c Condition) string {
	at := slices.IndexFunc(f.states, func(r reached) bool { return c.holds(r.state) })
	if at < 0 {
		return ""
	}

	return f.path(at)
}

// noEnd gives the nearest state from which no order of events reaches an end, or -1.
func (f life) noEnd(end Condition) int {
	at := map[string]int{}
	for i, r := range f.states {
		at[r.state.key()] = i
	}
	before := make([][]int, len(f.states))
	for _, t := range f.transitions {
		if t.To != nil {
			before[at[t.To.key()]] = append(before[at[t.To.key()]], at[t.From.key()])
		}
	}

	ends := make([]bool, len(f.states))
	var queue []int
	for i, r := range f.states {
		if end.holds(r.state) {
			ends[i] = true
			queue = append(queue, i)
		}
	}
	for ; len(queue) > 0; queue = queue[1:] {
		for _, from := range before[queue[0]] {
			if !ends[from] {
				ends[from] = true
				queue = append(queue, from)
			}
		}
	}

	return slices.Index(ends, false)
}

// Chart draws the reachable states as a Mermaid state diagram. It joins the events between the same
// two states and leaves out an event that changes nothing.
func (l Lifecycle) Chart() (string, error) {
	if problems := l.checkShape(); len(problems) > 0 {
		return "", fmt.Errorf("%s", strings.Join(problems, "; "))
	}
	found, err := l.explore()
	if err != nil {
		return "", err
	}

	var b strings.Builder
	b.WriteString("stateDiagram-v2\n")
	at := map[string]int{}
	for i, r := range found.states {
		at[r.state.key()] = i
		fmt.Fprintf(&b, "    state \"%s\" as s%d\n", strings.ReplaceAll(r.state.String(), "\"", "'"), i)
	}
	for i, r := range found.states {
		if r.from < 0 {
			fmt.Fprintf(&b, "    [*] --> s%d\n", i)
		}
	}

	type arrow struct{ from, to int }
	events := map[arrow][]string{}
	var arrows []arrow
	for _, t := range found.transitions {
		if t.To == nil || t.To.key() == t.From.key() {
			continue
		}
		a := arrow{at[t.From.key()], at[t.To.key()]}
		if events[a] == nil {
			arrows = append(arrows, a)
		}
		events[a] = append(events[a], t.Event)
	}
	for _, a := range arrows {
		fmt.Fprintf(&b, "    s%d --> s%d: %s\n", a.from, a.to, strings.Join(events[a], ", "))
	}
	for i, r := range found.states {
		if l.End != nil && l.End.holds(r.state) {
			fmt.Fprintf(&b, "    s%d --> [*]\n", i)
		}
	}

	return b.String(), nil
}

// Transitions lists what each event does in each reachable state, for a test that replays it.
func (l Lifecycle) Transitions() ([]Transition, error) {
	if problems := l.checkShape(); len(problems) > 0 {
		return nil, fmt.Errorf("%s", strings.Join(problems, "; "))
	}
	found, err := l.explore()

	return found.transitions, err
}

// words lists the names and the values that the lifecycle uses.
func (l Lifecycle) words() []string {
	used := map[string]bool{}
	for name, values := range l.Start {
		used[name] = true
		for _, value := range values {
			used[value] = true
		}
	}
	for event, cases := range l.Events {
		used[event] = true
		for _, c := range cases {
			for _, value := range c.Set {
				used[value] = true
			}
		}
	}

	return sortedKeys(used)
}
