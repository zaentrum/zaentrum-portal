package api

import (
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/config"
)

// portal#135: done ends a command with nothing sent, so a descriptor whose done
// doesn't name the values that say so, or that waits for what would never have
// begun, is left out as any that breaks a rule.
func TestADoneThatCantBeHeldToLeavesItsDescriptorOut(t *testing.T) {
	command := func(rest string) string {
		return `{"capabilityVersion": 2, "service": "sample", "commands": [
		  {"name": "clear", "summary": "", "method": "DELETE", "path": "/api/code", ` + rest + `}]}`
	}
	plan := func(done string) string { return `"confirm": {"plan": {"path": "/api/code"}, "done": ` + done + `}` }
	const good = `{"path": "set", "is": [false]}`
	for name, row := range map[string]struct{ rest, why string }{
		"no condition":         {plan(`{"path": "set"}`), "declares confirm.done without"},
		"is null":              {plan(`{"path": "set", "is": null}`), "declares confirm.done without"},
		"is nothing":           {plan(`{"path": "set", "is": []}`), "declares confirm.done without"},
		"null":                 {plan(`{"path": "set", "is": [false, null]}`), "declares confirm.done without"},
		"not":                  {plan(`{"path": "set", "not": [true]}`), "declares confirm.done without"},
		"set":                  {plan(`{"path": "set", "set": false}`), "declares confirm.done without"},
		"set beside is":        {plan(`{"path": "set", "is": [false], "set": false}`), "declares confirm.done without"},
		"no path":              {plan(`{"is": [false]}`), "declares confirm.done without"},
		"no plan":              {`"confirm": {"done": ` + good + `}`, "confirm.done and no plan"},
		"beside a wait":        {plan(good) + `, "wait": {"read": {"path": "/api/state"}}`, "confirm.done and a wait"},
		"that is no condition": {plan(`true`), "declares a confirm that is not"},
	} {
		t.Run(name, func(t *testing.T) {
			addon := declares(t, "", command(row.rest))
			in := newInstance(t, config.Config{}, proxied("sample", addon.URL))
			in.leftOutOfBoth("sample", row.why)
		})
	}
	for name, done := range map[string]string{"a list": good, "one value": `{"path": "set", "is": false}`} {
		t.Run(name, func(t *testing.T) {
			addon := declares(t, "", command(plan(done)))
			in := newInstance(t, config.Config{}, proxied("sample", addon.URL))
			if _, v2 := in.documents(); v2.service("sample") == nil {
				t.Errorf("the descriptor is kept; the log says: %s", in.log)
			}
		})
	}
}

// portal#135: what a done reads is no secret of the plan's answer: a command
// whose done goes by one is closed to automations, as one that binds by one.
func TestADoneThatReadsASecretClosesItsCommand(t *testing.T) {
	c := Command{Confirm: raw(`{"plan": {"path": "/p"}, "done": {"path": "key.set", "is": [false]}}`)}
	if !takesSecret(c, []string{"key"}) || takesSecret(c, []string{"token"}) {
		t.Error("done's path is held to the secrets")
	}
}
