package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// R.C21: the commands portal-api declares of storage. zae shows their answers
// as the descriptor says, so these tests hold what it says to what the routes
// answer, and its words to the chapter's (section Words of the CLI).

func declaredStorage(t *testing.T) map[string]Command {
	t.Helper()
	out := map[string]Command{}
	for _, c := range ownDescriptor().Commands {
		if strings.HasPrefix(c.Path, "/storage") {
			out[c.Name] = c
		}
	}
	return out
}

func TestRC21PortalDeclaresTheStorageCommands(t *testing.T) {
	declared := declaredStorage(t)
	read, measure := declared["storage"], declared["storage measure"]
	if len(declared) != 2 || read.Method != http.MethodGet || read.Path != "/storage" || read.Role != "admin" ||
		measure.Method != http.MethodPost || measure.Path != "/storage/measure" || measure.Role != "admin" ||
		len(read.Confirm) != 0 || len(measure.Confirm) != 0 || len(read.Wait) != 0 {
		t.Fatalf("portal-api declares %+v", declared)
	}
	// Ten of the largest titles, --limit for more and --all for every one.
	var page map[string]any
	if err := json.Unmarshal(read.Page, &page); err != nil || !jsonEqual(page, map[string]any{"size": "limit", "offset": "offset", "default": 10, "max": 199}) {
		t.Errorf("the pages: %s", read.Page)
	}
	var inputs []string
	for _, p := range read.Params {
		inputs = append(inputs, p.Name+" "+p.In+" "+p.Type)
	}
	if want := []string{"limit query int", "offset query int"}; !slices.Equal(inputs, want) {
		t.Errorf("storage takes %v, want %v", inputs, want)
	}
	w := waitOf(t, measure)
	if w.Read.Path != "/storage?library=no" || w.Until.Path != "request" || w.Until.Is != "{answer.request}" ||
		w.Failed == nil || w.Failed.Path != "measuringError" || w.As != "storage" || w.Limit != "2m" || w.Output != nil {
		t.Errorf("measure waits 2 minutes for request and prints what storage prints: %+v", w)
	}
}

func TestRC21TheStorageCommandsSayTheSpecificationsWords(t *testing.T) {
	declared := declaredStorage(t)
	var said, headings []string
	words := map[string]map[string]string{}
	var walk func(o declaredOutput)
	walk = func(o declaredOutput) {
		for _, l := range o.Lines {
			said = append(said, l.Text)
			for path, v := range l.Values {
				words[path] = v
			}
		}
		for _, c := range o.Columns {
			headings = append(headings, c.Heading)
			if c.Values != nil {
				words[c.Path] = c.Values
			}
		}
		for _, s := range o.Sections {
			walk(s)
		}
	}
	walk(outputOf(t, declared["storage measure"]))
	walk(outputOf(t, declared["storage"]))
	want := []string{
		"the volumes are being measured",
		"This platform is not run by the operator, so its volumes cannot be measured from here.",
		"The volumes could not be measured. {measuringError}",
		"library: packages {library.packagesBytes|bytes} · originals kept {library.originalsBytes|bytes} · extras {library.extrasBytes|bytes} · everything else {otherBytes|bytes}",
		"library: packages {library.packagesBytes|bytes} · originals kept {library.originalsBytes|bytes} · extras {library.extrasBytes|bytes}",
		"sums: partial · without a size {library.unsized}",
		"library: the catalog did not answer, so its figures are missing",
	}
	if !slices.Equal(said, want) {
		t.Errorf("the sentences:\n%q\nwant\n%q", said, want)
	}
	if want := []string{"volume", "size", "free", "measured", "database", "size", "title", "kind", "total"}; !slices.Equal(headings, want) {
		t.Errorf("the columns %v, want %v", headings, want)
	}
	wantWords := map[string]map[string]string{
		"type":       {"series": "show"},
		"otherBytes": {"null": "not measured"},
	}
	if !jsonEqual(words, wantWords) {
		t.Errorf("the words of the values %v, want %v", words, wantWords)
	}
}

// Every path `storage` prints or decides by is one GET /storage answers, and the
// part that pages is the last with items.
func TestRC21StorageReadsWhatTheRouteAnswers(t *testing.T) {
	e := newOpEnv(t)
	e.putStorage(func(p *storageParts) {
		p.status["conditions"] = condition("StorageMeasured", "False", "Failed", "job failed: no room")
	})
	c := e.withCatalog()
	answer := e.storage("?limit=10")

	var last string
	has := func(v any, path string) {
		t.Helper()
		if _, ok := pathIn(v, path); !ok {
			t.Errorf("GET /storage answers no %q: %v", path, v)
		}
	}
	var walk func(o declaredOutput)
	walk = func(o declaredOutput) {
		// The reason and the catalog's failure are said only where there is one.
		if o.When != nil && o.When.Path != "reason" && o.When.Path != "libraryError" {
			has(answer, o.When.Path)
		}
		for _, l := range o.Lines {
			if o.When != nil && o.When.Path == "libraryError" && o.When.Set != nil && *o.When.Set {
				continue
			}
			for _, m := range sentencePlace.FindAllStringSubmatch(l.Text, -1) {
				has(answer, m[1])
			}
			if l.When != nil {
				has(answer, l.When.Path)
			}
		}
		if o.Items != "" {
			last = o.Items
			has(answer, o.Items)
			list, _ := answer[o.Items].([]any)
			if len(list) == 0 {
				t.Fatalf("no row of %s to read", o.Items)
			}
			for _, col := range o.Columns {
				has(list[0], col.Path)
			}
		}
		for _, s := range o.Sections {
			walk(s)
		}
	}
	walk(outputOf(t, declaredStorage(t)["storage"]))
	if last != "largest" {
		t.Errorf("zae pages the last part with items: %q", last)
	}

	c.answer = `{"errors":[{"message":"no"}],"data":null}`
	has(e.storage(""), "libraryError")
	gone := newOpEnv(t)
	gone.withCatalog()
	if got := gone.storage(""); got["reason"] != "no-operator" {
		t.Errorf("without a resource: %v", got)
	}
}

// A part is printed only of an answer that holds it: what `storage measure`
// reads while it waits, and a further page, name no sums, and the first no
// titles either.
func TestRC21EachPartIsPrintedWhereItIsAnswered(t *testing.T) {
	e := newOpEnv(t)
	e.putStorage(nil)
	c := e.withCatalog()
	wait := waitOf(t, declaredStorage(t)["storage measure"])
	output := outputOf(t, declaredStorage(t)["storage"])

	// printed names the lines and tables zae prints of an answer: those whose
	// when holds, by is and set.
	printed := func(path string) (out []string) {
		t.Helper()
		answer := e.decodeBody(e.do(http.MethodGet, "/api/portal"+path, nil))
		holds := func(w *declaredOutputWhen) bool {
			if w == nil {
				return true
			}
			v, _ := pathIn(answer, w.Path)
			if w.Set != nil {
				list, isList := v.([]any)
				set := v != nil && v != false && v != "" && v != 0.0 && (!isList || len(list) > 0)
				return set == *w.Set
			}
			raw, _ := json.Marshal(v)
			return slices.ContainsFunc(w.Is, func(is json.RawMessage) bool { return string(is) == string(raw) })
		}
		for _, s := range output.Sections {
			if !holds(s.When) {
				continue
			}
			for _, l := range s.Lines {
				if holds(l.When) {
					out = append(out, strings.Fields(l.Text)[0])
				}
			}
			if s.Items != "" {
				out = append(out, s.Items)
			}
		}
		return out
	}
	for _, want := range []struct {
		path string
		out  []string
	}{
		{"/storage?limit=10", []string{"volumes", "library:", "sums:", "databases", "largest"}},
		{wait.Read.Path, []string{"volumes", "databases"}},
		{"/storage?limit=10&offset=50", []string{"volumes", "databases", "largest"}},
	} {
		if have := printed(want.path); !slices.Equal(have, want.out) {
			t.Errorf("%s prints %q, want %q", want.path, have, want.out)
		}
	}
	asked := len(c.queries)
	e.do(http.MethodGet, "/api/portal"+wait.Read.Path, nil)
	if len(c.queries) != asked {
		t.Errorf("the wait's read asks the catalog: %v", c.queries[asked:])
	}
}

// The wait ends on the read where the operator has answered the measuring that
// was asked for, and not before; one that failed says so on that read.
func TestRC21TheWaitEndsOnTheOperatorsAnswer(t *testing.T) {
	e := newOpEnv(t)
	e.putStorage(func(p *storageParts) {
		p.status["conditions"] = condition("StorageMeasured", "False", "Failed", "the run before failed")
	})
	e.withCatalog()
	rec := e.do(http.MethodPost, "/api/portal/storage/measure", nil)
	request, _ := e.decodeBody(rec)["request"].(string)
	wait := waitOf(t, declaredStorage(t)["storage measure"])
	read := func() map[string]any {
		return e.decodeBody(e.do(http.MethodGet, "/api/portal"+wait.Read.Path, nil))
	}
	if v, ok := pathIn(read(), wait.Until.Path); !ok || v == request {
		t.Errorf("before the answer, %s = %v", wait.Until.Path, v)
	}
	e.putStorage(func(p *storageParts) {
		p.status["storage"].(map[string]any)["request"] = request
		p.status["conditions"] = condition("StorageMeasured", "False", "Failed", "job failed: no room")
	})
	after := read()
	if v, _ := pathIn(after, wait.Until.Path); v != request {
		t.Errorf("after the answer, %s = %v, want %s", wait.Until.Path, v, request)
	}
	if v, _ := pathIn(after, wait.Failed.Path); v != "job failed: no room" {
		t.Errorf("a measuring that failed: %s = %v", wait.Failed.Path, v)
	}
}
