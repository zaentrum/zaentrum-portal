package api

import (
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

// The answer files of the runs, which their pages are built from: every run here
// is one the runner carried out against the test services. A run's id and the
// times the database gave are written as the same ones each time.

var (
	aRunID  = regexp.MustCompile(`\b[0-9a-f]{32}\b`)
	aMoment = regexp.MustCompile(`"(began|ended|until|at|stoppedAt)": "([0-9-]{10})T[0-9:]{8}Z"`)
)

// momentOf is what a moment of that name is written as.
var momentOf = map[string]string{"began": "09:00:00", "at": "09:00:00", "ended": "09:00:02", "stoppedAt": "09:00:01", "until": "09:05:00"}

// sameEachTime writes ids by the order they are first met in, and the database's
// times by their names. A time of the test's own clock stays.
func sameEachTime() func([]byte) []byte {
	ids := map[string]string{}
	return func(file []byte) []byte {
		file = aRunID.ReplaceAllFunc(file, func(id []byte) []byte {
			if _, met := ids[string(id)]; !met {
				ids[string(id)] = strings.Repeat("0", 30) + string([]byte{'0' + byte((len(ids)+1)/10), '0' + byte((len(ids)+1)%10)})
			}
			return []byte(ids[string(id)])
		})
		return aMoment.ReplaceAllFunc(file, func(found []byte) []byte {
			m := aMoment.FindSubmatch(found)
			if string(m[2]) == "2026-03-01" {
				return found
			}
			return []byte(`"` + string(m[1]) + `": "2026-03-01T` + momentOf[string(m[1])] + `Z"`)
		})
	}
}

// runPages takes the answers of starting, reading and stopping runs.
func runPages(p *pages, e *callEnv) {
	t := e.t
	t.Helper()
	p.e, p.normal = e.autoEnv, sameEachTime()
	// Every answer of a run has the marks its rows come to, in the state it is
	// in then.
	p.answered = func(of string, out jsonMap) {
		t.Helper()
		id, _ := out["id"].(string)
		if id != "" && (strings.Contains(of, " /automation-runs/") || strings.HasSuffix(of, "/start")) {
			marksHold(t, of, e.must(200, "GET", "/automation-runs/"+id+"?drawing=marks&limit=100", nil))
		}
	}
	defer func() { p.normal, p.answered = nil, nil }()

	step := func(command, id string, more ...string) string {
		return "kind: action\ncommand: " + command + "\nwith:\n  id: \"" + id + "\"\n" + strings.Join(more, "")
	}
	find := "kind: action\ncommand: catalog find\nwith:\n  search: \"new\"\n  kind: \"movie\"\n"
	queue := "kind: action\ncommand: catalog queue\nwith:\n  search: \"new\"\n"

	release := make(chan struct{})
	free := sync.OnceFunc(func() { close(release) })
	t.Cleanup(free)
	e.saying(func(w http.ResponseWriter, c tookCall) {
		w.Header().Set("Content-Type", "application/json")
		say := func(body string) { _, _ = w.Write([]byte(body)) }
		switch {
		// The one whose texts are all long: it is given much, answers much, and
		// what it began answers much.
		case c.claims.Sub == "own.wordy" && strings.Contains(c.body, "Again("):
			say(`{"data":{"done":{"job":"j1","log":"` + strings.Repeat("a line of the log. ", 200) + `"}}}`)
		case c.claims.Sub == "own.wordy":
			say(`{"data":{"done":{"id":"j1","state":"DONE","log":"` + strings.Repeat("a line of the job's log. ", 160) + `"}}}`)
		case strings.Contains(c.body, `"planfails"`) && strings.Contains(c.body, "Queueable"):
			say(`{"errors":[{"message":"the catalog is being read","extensions":{"code":"BUSY"}}]}`)
		case strings.Contains(c.body, `"hang"`):
			<-release
			say(`{"data":{"done":{"hold":true}}}`)
		case strings.Contains(c.body, `"refused"`):
			say(`{"errors":[{"message":"this title has no original","extensions":{"code":"NO_ORIGINAL"}}]}`)
		case strings.Contains(c.body, `"silent"`):
			http.Error(w, "down", http.StatusBadGateway)
		case strings.Contains(c.body, `"long"`):
			say(`{"data":{"done":{"hold":true,"log":"` + strings.Repeat("a line of the log. ", 4000) + `"}}}`)
		case strings.Contains(c.body, "Queueable"):
			say(`{"data":{"done":{"queueable":{"titles":3,"fingerprint":"f1"}}}}`)
		case strings.Contains(c.body, "Queue("):
			say(`{"data":{"done":{"message":"queued"}}}`)
		case strings.Contains(c.body, "Find("):
			say(`{"data":{"done":{"total":3}}}`)
		case strings.Contains(c.body, "Again("):
			say(`{"data":{"done":{"job":"j1"}}}`)
		case strings.Contains(c.body, "Job"):
			say(`{"data":{"done":{"id":"j0","state":"RUNNING"}}}`)
		default:
			say(`{"data":{"done":{"hold":true}}}`)
		}
	})
	e.catalog.serve(callCatalog(retried(jobWait)))

	publish := func(key, code string) string {
		t.Helper()
		e.later(time.Minute)
		e.publishedCode(key, code)
		return "own." + key
	}
	going := publish("going", handFlow("going", step("catalog hold", "hang")))
	timed := publish("timed", handFlow("waits", step("catalog hold", "t1"), "kind: wait\nfor: 1h\n"))
	acting := publish("acting", handFlow("acts", step("catalog again", "t1", "until-done: true\n")))
	pausing := publish("pausing", handFlow("pauses", "kind: wait\nfor: 1h\n", step("catalog hold", "t1")))
	// Monthly: the database's clock is today's, and a time of it may not come
	// while the test runs.
	night := "  - id: monthly\n    kind: schedule\n    cron: 0 3 1 * *\n    next: s0\n  - id: by-hand\n    kind: hand\n    next: s0\n" +
		"    takes:\n      - name: count\n        label: how many\n        type: int\n        least: 1\n        most: 10\n" +
		"      - name: note\n        label: note\n        type: text\n        default: \"\"\n"
	done := publish("done", startingFlow("finishes", night, find, queue,
		"kind: choose\nvalue: \"{s0.total}\"\ncases:\n  - name: some\n    least: 1\n    next: s3\notherwise: s3\n", "kind: end\noutcome: done\n"))
	failing := publish("failing", handFlow("fails", step("catalog hold", "t1"), step("catalog hold", "refused")))
	silent := publish("silent", handFlow("hears nothing", step("catalog hold", "silent", "retry:\n  times: 1\n  wait: 1s\n")))
	long := publish("long", handFlow("long answer", step("catalog hold", "long")))
	wordy := publish("wordy", handFlow("long texts", step("catalog again", strings.Repeat("a long id. ", 300), "until-done: true\n")))
	planless := publish("planless", handFlow("plans in vain", "kind: action\ncommand: catalog queue\nwith:\n  search: \"planfails\"\n"))
	lately := publish("lately", handFlow("goes on late",
		step("catalog again", "t1", "until-done: true\nlimit: 3s\nnext: s1\nlate: s1\n"), "kind: end\noutcome: done\n"))
	stopping := publish("leaving", handFlow("is withdrawn", "kind: wait\nfor: 1h\n"))

	const run = "/automation-runs/"
	// reaches waits until the run stands as said, and takes its page.
	reaches := func(file, id, where string) jsonMap {
		t.Helper()
		eventually(t, file, func() bool {
			return e.count(`SELECT count(*) FROM automation_runs WHERE id = $1 AND `+where, id) == 1
		})
		return p.take(file, 200, "GET", run+id, nil)
	}
	start := func(file, name string, body any) string {
		t.Helper()
		id, _ := p.take(file, 201, "POST", "/automations/"+name+"/start", body)["id"].(string)
		return id
	}

	p.take("runs-none", 200, "GET", "/automations/"+done+"/runs", nil)
	p.take("run-none", 404, "GET", run+"0123456789abcdef", nil)

	// What a start answers, taken with no runner yet: the run waits.
	finished := start("run-started", done, jsonMap{"input": jsonMap{"count": 3}})
	stop := e.running()
	reaches("run-done", finished, `ended_at IS NOT NULL`)
	p.take("run-done-steps", 200, "GET", run+finished+"?limit=2&offset=1", nil)

	before := len(e.calls())
	first := e.pressed(going, nil)
	eventually(t, "the call has arrived", func() bool { return len(e.calls()) == before+1 })
	p.take("run-going", 200, "GET", run+first, nil)
	reaches("run-waiting-place", e.pressed(going, nil), `state = 'waiting' AND waits_for = 'place'`)

	reaches("run-waiting-time", e.pressed(timed, nil), `waits_for = 'clock'`)
	reaches("run-waiting-action", e.pressed(acting, nil), `waits_for = 'action'`)

	id := e.pressed(pausing, nil)
	eventually(t, "it waits", func() bool {
		return e.count(`SELECT count(*) FROM automation_runs WHERE id = $1 AND waits_for = 'clock'`, id) == 1
	})
	e.must(200, "POST", "/automations/"+pausing+"/pause", nil)
	reaches("run-paused", id, `state = 'paused'`)
	p.take("run-stop", 200, "POST", run+id+"/stop", nil)
	reaches("run-stopped", id, `ended_at IS NOT NULL`)
	p.take("run-stop-ended", 409, "POST", run+id+"/stop", nil)
	p.take("run-stop-none", 404, "POST", run+"0123456789abcdef/stop", nil)

	reaches("run-failed", e.pressed(failing, nil), `ended_at IS NOT NULL`)
	reaches("run-failed-no-answer", e.pressed(silent, nil), `ended_at IS NOT NULL`)
	reaches("run-cut-answer", e.pressed(long, nil), `ended_at IS NOT NULL`)

	// Its steps with the beginnings of their texts, and one of them whole.
	all := e.pressed(wordy, nil)
	reaches("run-short-texts", all, `ended_at IS NOT NULL`)
	p.take("run-step", 200, "GET", run+all+"?step=s0:1", nil)
	reaches("run-plan-failed", e.pressed(planless, nil), `ended_at IS NOT NULL`)
	reaches("run-late", e.pressed(lately, nil), `ended_at IS NOT NULL`)
	// A run a schedule's time made, as the runner makes one there.
	reaches("run-by-schedule", e.scheduled(done, "monthly"), `ended_at IS NOT NULL`)
	left := e.pressed(stopping, nil)
	eventually(t, "it waits", func() bool {
		return e.count(`SELECT count(*) FROM automation_runs WHERE id = $1 AND waits_for = 'clock'`, left) == 1
	})
	e.must(200, "POST", "/automations/"+stopping+"/withdraw", nil)
	reaches("run-withdrawn", left, `ended_at IS NOT NULL`)

	e.pressed(done, jsonMap{"input": jsonMap{"count": 1}})
	// The first, the schedule's and this one.
	eventually(t, "the third has ended", func() bool {
		return e.count(`SELECT count(*) FROM automation_runs WHERE automation = $1 AND ended_at IS NOT NULL`, done) == 3
	})
	p.take("runs", 200, "GET", "/automations/"+done+"/runs", nil)
	p.take("list-runs", 200, "GET", "/automations", nil)
	p.take("automation-runs", 200, "GET", "/automations/"+done, nil)
	stop()
	free()

	// Each refusal of a start.
	refused := func(file string, status int, name string, body any) {
		t.Helper()
		p.take(file, status, "POST", "/automations/"+name+"/start", body)
	}
	refused("start-unknown", 404, "own.none", nil)
	e.ship("gone", handFlow("gone", "kind: end\noutcome: done\n"))
	e.must(200, "GET", "/automations", nil)
	e.approve("zaentrum.gone", 1)
	e.ship("gone", "")
	refused("start-removed", 409, "zaentrum.gone", nil)
	e.draft("sketch", handFlow("sketch", "kind: end\noutcome: done\n"))
	refused("start-not-approved", 409, "own.sketch", nil)
	e.api.cfg.AutomationsEnabled = false
	refused("start-off", 409, done, nil)
	e.api.cfg.AutomationsEnabled = true
	e.must(200, "POST", "/automations/"+failing+"/pause", nil)
	refused("start-paused", 409, failing, nil)
	cron := "  - id: nightly\n    kind: schedule\n    cron: 0 3 * * *\n    next: s0\n"
	refused("start-no-hand", 409, publish("clock", startingFlow("clock", cron, "kind: end\noutcome: done\n")), nil)
	two := publish("two", startingFlow("two", "  - id: all\n    kind: hand\n    title: everything\n    next: s0\n  - id: one\n    kind: hand\n"+
		"    title: one title\n    next: s0\n", "kind: end\noutcome: done\n"))
	refused("start-needed", 400, two, nil)
	refused("start-unknown-start", 400, two, jsonMap{"start": "none"})
	refused("start-not-declared", 400, done, jsonMap{"input": jsonMap{"count": 1, "other": true}})
	refused("start-value-missing", 400, done, jsonMap{"input": jsonMap{}})
	refused("start-value", 400, done, jsonMap{"input": jsonMap{"count": 11}})
}
