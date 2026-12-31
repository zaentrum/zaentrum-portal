package runner

import (
	"slices"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
)

// The start by a fact, the wait for one and the question are open (R.C49).
func TestRC49FactsAndQuestionsRun(t *testing.T) {
	if slices.Contains(NotYet.Starts, ByFact) || slices.Contains(NotYet.Steps, "ask") || slices.Contains(NotYet.Steps, "wait") {
		t.Errorf("not yet: %v %v", NotYet.Starts, NotYet.Steps)
	}
}

// What the list says runs is what the runner has code for, and the other way
// round (R.C33): a step of each kind there is asked for, and a kind of start is
// one a run is made of. What is built and not open yet is named here.
func TestRC33WhatRunsIsOneList(t *testing.T) {
	sample := map[string]string{
		"action":   "kind: action\n    command: catalog scan\n",
		"choose":   "kind: choose\n    value: \"1\"\n    cases:\n      - name: some\n        least: 1\n        next: a\n    otherwise: a\n",
		"each":     "kind: each\n    in: \"{start.items}\"\n    first: t\n    steps:\n      - id: t\n        kind: end\n",
		"parallel": "kind: parallel\n    branches:\n      - name: one\n        first: t\n        steps:\n          - id: t\n            kind: end\n",
		"wait":     "kind: wait\n    for: 1m\n",
		"ask":      "kind: ask\n    show:\n      x: y\n",
		"tell":     "kind: tell\n    show:\n      x: y\n",
		"script":   "kind: script\n    code: \"x = 1\"\n",
		"flow":     "kind: flow\n    flow: own.other\n",
		"model":    "kind: model\n    question: a\n    answer:\n      - name: sure\n        type: bool\n",
		"answer":   "kind: answer\n    outcome: done\n",
		"end":      "kind: end\n    outcome: done\n",
	}
	built := flow.NotYet{Starts: []string{ByFlow, ByFailure}, Steps: []string{"flow"}}
	starts, steps := flow.Kinds(flow.NotYet{})
	for _, kind := range steps {
		body, there := sample[kind]
		if !there {
			t.Errorf("no sample of a step of the kind %s", kind)
			continue
		}
		g := newRig(t, parsed(t, flowText("  - id: a\n    "+body)), nil, nil)
		g.write(Entry{Kind: kindPlace})
		_, err := g.run.Next(g.now, g.load)
		if listed := !slices.Contains(NotYet.Steps, kind) || slices.Contains(built.Steps, kind); listed != (err == nil) {
			t.Errorf("a step of the kind %s: listed to run %v, and the runner says %v", kind, listed, err)
		}
	}
	for _, kind := range starts {
		if listed, made := !slices.Contains(NotYet.Starts, kind) || slices.Contains(built.Starts, kind), slices.Contains(built.Starts, kind) || kind == ByHand || kind == BySchedule || kind == ByFact; listed != made {
			t.Errorf("a start of the kind %s: listed to run %v, and a run is made of it %v", kind, listed, made)
		}
	}
	for _, kind := range NotYet.Steps {
		if !slices.Contains(steps, kind) {
			t.Errorf("%s is no kind of step", kind)
		}
	}
}
