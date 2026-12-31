package flow

// RunsAt is a step that runs another automation: the path of the field that
// names it, and the automation's full name.
type RunsAt struct{ Path, Flow string }

// Runs are those of a definition, the ones in frames too, in their order.
func Runs(d Definition) []RunsAt {
	out := []RunsAt{}
	var walk func(steps any, path string)
	walk = func(steps any, path string) {
		for _, x := range items(steps) {
			s, _ := x.(M)
			at := path + "/" + seg(str(s["id"]))
			if name := str(s["flow"]); s["kind"] == "flow" && name != "" {
				out = append(out, RunsAt{Path: at + "/flow", Flow: name})
			}
			walk(s["steps"], at+"/steps")
			for _, b := range items(s["branches"]) {
				branch, _ := b.(M)
				walk(branch["steps"], at+"/branches/"+seg(str(branch["name"]))+"/steps")
			}
		}
	}
	walk(d["steps"], "steps")
	return out
}
