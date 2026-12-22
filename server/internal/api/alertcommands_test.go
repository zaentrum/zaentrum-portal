package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/alerts"
	"github.com/zaentrum/zaentrum-portal/server/internal/k8s/k8sfake"
	"github.com/zaentrum/zaentrum-portal/server/internal/mail/mailtest"
)

// R.C25: the commands portal-api declares of the alerts. zae shows their
// answers as the descriptor says, so these tests hold what it says to what the
// routes answer, and its words to the chapter's.

func declaredAlerts(t *testing.T) map[string]Command {
	t.Helper()
	out := map[string]Command{}
	for _, c := range ownDescriptor().Commands {
		if strings.HasPrefix(c.Path, "/alerts") {
			out[c.Name] = c
		}
	}
	return out
}

func TestRC25PortalDeclaresTheAlertCommands(t *testing.T) {
	declared := declaredAlerts(t)
	if len(declared) != 4 {
		t.Errorf("four commands of the alerts: %v", declared)
	}
	for _, want := range []struct {
		name, method, path string
		asks               bool
		inputs             []string
	}{
		{"alerts", "GET", "/alerts", false, nil},
		{"alerts set", "PATCH", "/alerts/settings", true, []string{"partNotReadyMinutes body int", "volumeFullPercent body int",
			"certificateDays body int", "backupAgeDays body int", "mail body bool"}},
		{"alerts read", "POST", "/alerts/{id}/read", false, []string{"id path "}},
		{"alerts read-all", "POST", "/alerts/read-all", false, nil},
	} {
		c := declared[want.name]
		var inputs []string
		for _, p := range c.Params {
			inputs = append(inputs, p.Name+" "+p.In+" "+p.Type)
		}
		if c.Method != want.method || c.Path != want.path || c.Role != "admin" || (len(c.Confirm) > 0) != want.asks || !slices.Equal(inputs, want.inputs) {
			t.Errorf("%s is %+v, with %q", want.name, c, inputs)
		}
	}
	if p := declared["alerts read"].Params; len(p) != 1 || !p[0].Positional || !p[0].Required {
		t.Errorf("alerts read takes the id as its argument: %+v", p)
	}
}

// What `alerts set` sends of an input is what the route takes under its name,
// written into spec.alerts.
func TestRC25AlertsSetWritesEachSetting(t *testing.T) {
	c := declaredAlerts(t)["alerts set"]
	var body map[string]string
	if err := json.Unmarshal(c.Body, &body); err != nil {
		t.Fatal(err)
	}
	given := map[string]any{"partNotReadyMinutes": 30.0, "volumeFullPercent": 80.0, "certificateDays": 21.0, "backupAgeDays": 3.0, "mail": false}
	sent := map[string]any{}
	for field, place := range body {
		sent[field] = given[strings.Trim(place, "{}")]
	}
	e := newAlertEnv(t, mailtest.Options{})
	e.status(nil, e.allReady())
	if rec := e.do(adminPortal, c.Method, "/api/portal"+c.Path, sent); rec.Code != http.StatusOK {
		t.Fatalf("%s %s = %d %s", c.Method, c.Path, rec.Code, rec.Body)
	}
	spec := e.kube.Object("zaentrums", "zaentrum")["spec"].(map[string]any)["alerts"]
	if !jsonEqual(spec, given) {
		t.Errorf("spec.alerts = %v, want %v", spec, given)
	}
	if out := outputOf(t, c); len(out.Lines) != 1 || out.Lines[0].Text != "Saved." {
		t.Errorf("it says %+v", out)
	}
}

// printedRows are the rows zae prints of a section's items, each as its
// columns' values, words in place of what they stand for.
func printedRows(t *testing.T, answer any, s declaredOutput) (rows [][]string) {
	t.Helper()
	v, _ := pathIn(answer, s.Items)
	list, _ := v.([]any)
	for _, item := range list {
		var row []string
		for _, col := range s.Columns {
			v, ok := pathIn(item, col.Path)
			if !ok {
				t.Fatalf("GET /alerts answers no %q of %s: %v", col.Path, s.Items, item)
			}
			text, _ := v.(string)
			if word, ok := col.Values[text]; ok {
				text = word
			}
			row = append(row, text)
		}
		rows = append(rows, row)
	}
	return rows
}

func TestRC25AlertsPrintsWhatIsWatchedAndTheAlerts(t *testing.T) {
	e := newAlertEnv(t, mailtest.Options{})
	read := func() any {
		return decodeAs[map[string]any](t, e.do(adminPortal, http.MethodGet, "/api/portal/alerts", nil))
	}
	sections := outputOf(t, declaredAlerts(t)["alerts"]).Sections
	if len(sections) != 3 {
		t.Fatalf("alerts prints %+v", sections)
	}
	notRun, watched, list := sections[0], sections[1], sections[2]

	e.status(map[string]any{"partNotReadyMinutes": 1, "backupAgeDays": 1}, e.notReady(time.Hour))
	e.round()
	e.pass(time.Minute)
	e.status(map[string]any{"partNotReadyMinutes": 1, "backupAgeDays": 1}, e.allReady())
	e.round()
	e.pass(time.Minute)
	e.status(map[string]any{"partNotReadyMinutes": 1, "backupAgeDays": 1}, e.notReady(time.Hour))
	e.api.checkAlerts(context.Background())

	answer := read()
	for i, want := range [][]string{
		{"A part is not ready", "for 1 minute", "1 part is not ready"},
		{"A volume is almost full", "at 90 % full", "not watched: update the operator, which measures the volumes"},
		{"The certificate ends soon", "within 14 days", "not watched: the platform serves no certificate of its own"},
		{"No good backup", "for 1 day, or when the last one failed", "the newest is from 20 November 2026, 11:02 UTC"},
		{"An update failed", "when a rollout gives up, or the check after an update fails", "1.4.0 runs"},
	} {
		if rows := printedRows(t, answer, watched); len(rows) != 5 || !slices.Equal(rows[i], want) {
			t.Errorf("what is watched prints %q, want %q", rows, want)
		}
	}
	rows := printedRows(t, answer, list)
	if len(rows) != 2 || rows[0][1] != "active" || rows[0][4] != "" || rows[1][1] != "ended" || rows[1][4] == "" || rows[1][0] == "" ||
		rows[1][2] != "A part is not ready: chino-api" || rows[1][3] == "" || !strings.HasPrefix(rows[1][5], "sent to ") {
		t.Errorf("the alerts print %q", rows)
	}
	var headings []string
	for _, s := range sections {
		for _, c := range s.Columns {
			headings = append(headings, c.Heading)
		}
	}
	if want := []string{"alert", "when", "now", "id", "state", "title", "started", "ended", "mail"}; !slices.Equal(headings, want) {
		t.Errorf("the columns %q, want %q", headings, want)
	}

	// Each sentence where its case is answered.
	if l := list.Lines; len(l) != 1 || l[0].Text != "No alert is active." || l[0].When == nil || l[0].When.Path != "alerts" || l[0].When.Set == nil || *l[0].When.Set {
		t.Errorf("without an alert it says %+v", l)
	}
	if len(notRun.Lines) != 1 || notRun.Lines[0].Text != refuseAlertsNotRunByOperator.Message || notRun.When.Path != "reason" || string(notRun.When.Is[0]) != `"no-operator"` {
		t.Errorf("without the operator it says %+v", notRun)
	}
	for _, s := range []declaredOutput{watched, list} {
		if s.When == nil || s.When.Path != "available" || len(s.When.Is) != 1 || string(s.When.Is[0]) != "true" {
			t.Errorf("%s is printed %+v, want where the operator runs the platform", s.Items, s.When)
		}
	}

	// A status that cannot be read leaves no threshold and says so.
	e.kube.Fail = func(c k8sfake.Call) (int, string, bool) {
		return http.StatusServiceUnavailable, "unavailable", c.Method == http.MethodGet
	}
	for i, row := range printedRows(t, read(), watched) {
		if (row[1] == "") != (alerts.Kinds[i] != alerts.UpdateFailed) || row[2] != "couldn't load" {
			t.Errorf("unread, what is watched prints %q", row)
		}
	}
}
