package flow

import "testing"

func TestRetitleChangesTheTitleAlone(t *testing.T) {
	const rest = "starts: []\nsteps: []\n"
	for name, c := range map[string]struct{ code, title, want string }{
		"plain": {"# top\nflow: 1\ntitle: old one\n" + rest, "new", "# top\nflow: 1\ntitle: new\n" + rest},
		"in quotes, a remark behind": {"flow: 1\ntitle: \"old # no remark\"   # kept\n" + rest, "new",
			"flow: 1\ntitle: new   # kept\n" + rest},
		"in single quotes":   {"flow: 1\ntitle: 'it''s old' #kept\n" + rest, "new", "flow: 1\ntitle: new #kept\n" + rest},
		"a name in quotes":   {"flow: 1\n\"title\": old\n" + rest, "new", "flow: 1\n\"title\": new\n" + rest},
		"after other fields": {"flow: 1\n" + rest + "# last\ntitle: old\n", "new", "flow: 1\n" + rest + "# last\ntitle: new\n"},
		"literal, empty lines behind": {"flow: 1\ntitle: | # kept\n  old\n  older\n\n# next\n" + rest, "new",
			"flow: 1\ntitle: new # kept\n\n# next\n" + rest},
		"literal at the end": {"flow: 1\n" + rest + "title: |-\n  old\n", "new", "flow: 1\n" + rest + "title: new\n"},
		"missing":            {"# top\nflow: 1 # form\n# the starts\n" + rest, "new", "# top\nflow: 1 # form\ntitle: new\n# the starts\n" + rest},
		"missing, flow last": {"starts: []\nsteps: []\nflow: 1", "new", "starts: []\nsteps: []\nflow: 1\ntitle: new"},
		"needs quotes":       {"flow: 1\ntitle: old\n" + rest, "yes: \"no\" #1", "flow: 1\ntitle: \"yes: \\\"no\\\" #1\"\n" + rest},
		"a word of YAML":     {"flow: 1\ntitle: old\n" + rest, "true", "flow: 1\ntitle: \"true\"\n" + rest},
		"a mark, CRLF":       {"\ufefftitle: old\r\nflow: 1\r\n", "new", "\ufefftitle: new\r\nflow: 1\r\n"},
		"missing, CRLF":      {"flow: 1\r\nsteps: []\r\n", "new", "flow: 1\r\ntitle: new\r\nsteps: []\r\n"},
		"the same":           {"flow: 1\ntitle: \"new\"\n", "new", "flow: 1\ntitle: \"new\"\n"},
	} {
		got := Retitle(c.code, c.title)
		if got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
		if d, _, err := Parse(got); err != nil || d["title"] != c.title {
			t.Errorf("%s: reads as %v, %v", name, d["title"], err)
		}
	}
}

func TestRetitleKeepsWhatHasAFault(t *testing.T) {
	for name, code := range map[string]string{
		"folded":       "flow: 1\ntitle: >\n  old\nsteps: []\n",
		"a list":       "- title: old\n",
		"a text":       "old\n",
		"no code":      "",
		"another flow": "flow: 2\ntitle: old\n",
		"twice":        "flow: 1\ntitle: old\ntitle: older\n",
	} {
		if got := Retitle(code, "new"); got != code {
			t.Errorf("%s: %q", name, got)
		}
	}
}
