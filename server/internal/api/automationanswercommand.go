package api

import "net/http"

// answerCommand answers what a run asks, for an admin at a terminal.
func answerCommand() Command {
	return Command{
		Name: "automations answer", Summary: "answers a question a run asks",
		Method: http.MethodPost, Path: "/automation-runs/{id}/answer", Role: "admin",
		Params: []Param{
			{Name: "id", In: "path", Type: "string", Required: true, Positional: true, Summary: "the run's id, as automations runs lists it"},
			{Name: "yes", In: "body", Type: "string", Required: true, Positional: true, Values: raw(`["yes", "no"]`), Summary: "the answer"},
			{Name: "step", In: "body", Type: "string", Summary: "the step's path, where the run has asked more than one"},
		},
		Body:    raw(`{"step": "{step}", "yes": "{yes}"}`),
		Confirm: raw(`{}`),
		Output:  raw(`{"fields": ` + runFields + `}`),
	}
}
