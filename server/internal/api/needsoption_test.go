package api

import (
	"encoding/json"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/config"
)

const needsAddon = `{"capabilityVersion": 2, "service": "sample", "commands": [
  {"name": "set", "summary": "", "method": "PATCH", "path": "/a", "needsOption": true},
  {"name": "run", "summary": "", "method": "POST", "path": "/b", "needsOption": false},
  {"name": "old", "summary": "", "method": "POST", "path": "/c"},
  {"name": "null", "summary": "", "method": "POST", "path": "/d", "needsOption": null}]}`

// needsOption goes on as the service says it: true, false and left out.
func TestDiscoveryPassesNeedsOptionOn(t *testing.T) {
	addon := declares(t, "", needsAddon)
	in := newInstance(t, config.Config{}, proxied("sample", addon.URL))
	found, ok := in.api.discover(t.Context())
	if !ok {
		t.Fatal(in.said())
	}
	var doc struct {
		Services []struct {
			Service  string           `json:"service"`
			Commands []map[string]any `json:"commands"`
		} `json:"services"`
	}
	if err := json.Unmarshal(found.v2, &doc); err != nil {
		t.Fatal(err)
	}
	got := map[string]any{}
	for _, s := range doc.Services {
		if s.Service != "sample" {
			continue
		}
		for _, c := range s.Commands {
			v, there := c["needsOption"]
			if !there {
				v = "left out"
			}
			got[c["name"].(string)] = v
		}
	}
	want := map[string]any{"set": true, "run": false, "old": "left out", "null": "left out"}
	if !jsonEqual(got, want) {
		t.Errorf("needsOption = %v, want %v\n%s", got, want, found.v2)
	}
}

// A descriptor of version 1 declares no such word, so none goes on from it.
func TestADescriptorOfVersion1HasNoNeedsOption(t *testing.T) {
	d := Descriptor{Commands: []Command{{Name: "set", NeedsOption: new(bool)}}}
	d.asVersion1()
	if d.Commands[0].NeedsOption != nil {
		t.Error("needsOption stayed on a command of version 1")
	}
}

// A value that is no true or false leaves the descriptor out, as one of an
// input's required does.
func TestANeedsOptionThatIsNoBoolLeavesItsDescriptorOut(t *testing.T) {
	isLeftOut(t, `{"capabilityVersion": 2, "service": "sample", "commands": [
	  {"name": "set", "summary": "", "method": "PATCH", "path": "/a", "needsOption": "yes"}]}`,
		"a field of it is not what a descriptor declares")
}
