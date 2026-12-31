package api

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/auth/authtest"
)

// The palette (R.C47) and the answers the pages build it from.

// opened is a command of the catalog, open to automations as fields say, with
// what else it declares.
func opened(name, operation string, fields jsonMap, more jsonMap) jsonMap {
	c := autoCommand(name, operation, fields)
	for k, v := range more {
		c[k] = v
	}
	return c
}

// paletteCatalog is a part of what the catalog declares: a read by pages, a
// change on one title, a change with a plan and a wait, and more.
func paletteCatalog(more ...jsonMap) jsonMap {
	rules := jsonMap{"not-packaged": "NOT_PACKAGED", "over-size-cap": "OVER_SIZE_CAP"}
	message := jsonMap{"lines": []jsonMap{{"text": "{message}"}}}
	commands := []jsonMap{
		opened("failed", "query", openRead("title", "log"), jsonMap{
			"summary": "the titles that failed",
			"params":  []jsonMap{input("step", "string", nil), input("limit", "int", nil), input("offset", "int", nil)},
			"page":    jsonMap{"size": "limit", "default": 50, "max": 200, "offset": "offset", "total": "failedTotal"},
			"output": jsonMap{"items": "failed", "columns": []jsonMap{
				{"heading": "id", "path": "itemId"}, {"heading": "title", "path": "itemTitle"}, {"heading": "step", "path": "step"}}},
		}),
		opened("retry", "mutation", openChange("title"), jsonMap{
			"summary": "retries one failed title",
			"params": []jsonMap{input("id", "string", jsonMap{"required": true, "positional": true}),
				input("step", "string", jsonMap{"required": true})},
			"confirm": jsonMap{}, "output": message,
		}),
		opened("retry all", "mutation", openChange("title"), jsonMap{
			"summary": "retries every failed title",
			"params":  []jsonMap{input("step", "string", nil)},
			"confirm": jsonMap{}, "output": message,
		}),
		opened("unhold", "mutation", merged(openChange("title"), jsonMap{"letsGo": true}), jsonMap{
			"summary": "lets an original go again",
			"params":  []jsonMap{input("id", "string", jsonMap{"required": true, "positional": true})},
			"confirm": jsonMap{"plan": jsonMap{"body": jsonMap{"query": "query Title { title }"}}},
		}),
		opened("rework matching", "mutation", openChange("title"), jsonMap{
			"summary": "queues every title that matches",
			"params": []jsonMap{
				input("search", "string", nil),
				input("kind", "string", jsonMap{"values": jsonMap{"movie": "MOVIE", "episode": "EPISODE"}}),
				input("rule", "list", jsonMap{"values": rules}),
			},
			"confirm": jsonMap{"plan": jsonMap{"body": jsonMap{"query": "query Queueable { libraryCompliance { queueable { titles } } }"},
				"output": jsonMap{"fields": []jsonMap{{"label": "titles", "path": "queueable.titles"}}}}},
			"wait": jsonMap{"read": jsonMap{"body": jsonMap{"query": "query Waited { processing { originals } }"}}, "until": jsonMap{"path": "originals", "is": []any{0}}},
			"output": jsonMap{"lines": []jsonMap{{"text": "{message}"}}, "sections": []jsonMap{
				{"title": "left out", "items": "skippedTitles", "columns": []jsonMap{{"heading": "id", "path": "itemId"}, {"heading": "why", "path": "reason"}}}}},
		}),
		opened("rules", "query", openRead("title"), jsonMap{
			"summary": "what breaks the library's rules",
			"params": []jsonMap{
				input("sort", "string", jsonMap{"values": jsonMap{"size": "PACKAGE_SIZE", "title": "TITLE"}, "default": "PACKAGE_SIZE"}),
				input("descending", "bool", jsonMap{"default": true}),
				input("rule", "list", jsonMap{"values": rules}),
				input("first", "int", nil),
			},
			"page": jsonMap{"size": "first", "max": 200},
			"output": jsonMap{"sections": []jsonMap{
				{"fields": []jsonMap{{"label": "titles checked", "path": "checkedTitles", "format": "count"}}},
				{"title": "titles", "items": "rows", "columns": []jsonMap{{"heading": "id", "path": "itemId"}, {"heading": "title", "path": "title"}}},
			}},
		}),
	}
	return catalogDescriptor(append(commands, more...)...)
}

// closedCommands say automation and are closed all the same, each for one
// reason.
func closedCommands() []jsonMap {
	return []jsonMap{
		opened("restore", "mutation", openChange(), jsonMap{"params": []jsonMap{input("from", "file", nil)}}),
		opened("link", "query", openRead(), jsonMap{"params": []jsonMap{input("word", "string", jsonMap{"secret": true})}}),
		opened("purge", "mutation", openRead(), nil),
		opened("sweep originals", "mutation", openChange(), jsonMap{
			"confirm": jsonMap{"plan": jsonMap{"method": "POST", "path": "/planned"}}}),
	}
}

// stepsPages takes the palette's answers: every service's answered, one that
// didn't, and commands left out. TestAutomationsPages runs it.
func stepsPages(p *pages) {
	e := p.e
	t := e.t
	t.Helper()
	e.catalog.serve(paletteCatalog())
	e.install()
	e.api.loadNow(context.Background())
	p.take("steps", 200, "GET", "/automation-steps", nil)

	e.addon.set(true)
	p.take("steps-no-answer", 200, "GET", "/automation-steps", nil)

	e.addon.set(false)
	e.catalog.serve(paletteCatalog(closedCommands()...))
	invalidateDiscovery()
	p.take("steps-left-out", 200, "GET", "/automation-steps", nil)
}

// A command added to a descriptor is a step without a change to portal-api,
// and one taken away is none (R.C47).
func TestRC47ACommandAddedIsAStep(t *testing.T) {
	e := newAutoEnv(t)
	names := func() []string {
		t.Helper()
		out := e.must(200, "GET", "/automation-steps", nil)
		all := []string{}
		for _, s := range out["services"].([]any) {
			for _, c := range s.(jsonMap)["commands"].([]any) {
				all = append(all, c.(jsonMap)["name"].(string))
			}
		}
		return all
	}
	if got, want := names(), []string{"catalog failed", "catalog retry all",
		"portal storage", "portal automations pause", "portal automations resume", "portal automations runs",
		"portal automations run"}; !slices.Equal(got, want) {
		t.Fatalf("the steps are %q, want %q", got, want)
	}
	e.catalog.serve(catalogDescriptor(autoCommand("failed", "query", openRead("title")),
		autoCommand("new thing", "query", openRead())))
	invalidateDiscovery()
	if got := names(); !slices.Contains(got, "catalog new thing") || slices.Contains(got, "catalog retry all") {
		t.Errorf("after the descriptor changed the steps are %q", got)
	}
}

// The palette waits for no service: it says what was read last.
func TestRC47ThePaletteWaitsForNoService(t *testing.T) {
	e := newAutoEnv(t)
	e.must(200, "GET", "/automation-steps", nil)
	release := e.catalog.hold()
	defer release()
	invalidateDiscovery()
	e.asleep = true
	// A reading of the held service takes seconds before it is given up.
	started := time.Now()
	out := e.must(200, "GET", "/automation-steps", nil)
	if took := time.Since(started); took > platformReadTimeout/2 {
		t.Errorf("the palette waited %s", took)
	}
	if names := out["services"].([]any); len(names) == 0 {
		t.Errorf("no step of what was read last: %v", out)
	}
}

// Its kinds are those the platform runs now, and its page's are admins'.
func TestRC47ThePalettesKindsAndWhoReadsIt(t *testing.T) {
	e := newAutoEnv(t)
	out := e.must(200, "GET", "/automation-steps", nil)
	for key, want := range map[string]string{"starts": "hand schedule fact flow failed", "steps": "action choose each parallel wait ask tell script flow end",
		"automations": "", "points": "", "facts": "", "adapters": ""} {
		got := []string{}
		for _, x := range out[key].([]any) {
			got = append(got, x.(string))
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s: %q, want %q", key, got, want)
		}
	}
	if rec := e.do(nil, "GET", "/automation-steps", nil); rec.Code != 401 {
		t.Errorf("nobody = %d", rec.Code)
	}
	if rec := e.do(authtest.Person("zaentrum-web", "third"), "GET", "/automation-steps", nil); rec.Code != 403 {
		t.Errorf("a person = %d", rec.Code)
	}
}
