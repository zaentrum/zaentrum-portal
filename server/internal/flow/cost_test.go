//go:build !race

package flow

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
)

// No code that is read takes reading and checking past 100 MB or 2 seconds,
// however it is made: allocated, not held. Without the race detector, under
// which both are several times more.
func TestTheWorstCodeCostsLittle(t *testing.T) {
	head := "flow: 1\ntitle: x\nstarts:\n  - id: go\n    kind: hand\n    next: a\nsteps:\n"
	long := func(total int) string {
		name := strings.Repeat("n", total/2)
		var b strings.Builder
		b.WriteString(head + "  - id: a\n    kind: parallel\n    branches:\n      - name: " + name + "\n        steps:\n")
		for i := 0; b.Len() < total-200; i++ {
			fmt.Fprintf(&b, "        - id: b%d\n          no: x\n", i)
		}
		return b.String()
	}
	// An each that walks itself, its items named by the ten thousand.
	circle := func(parts, values int) string {
		return head + "  - id: a\n    kind: each\n    in: \"{a.item" + strings.Repeat(".x", parts) + "}\"\n    first: b\n" +
			"    steps:\n      - id: b\n        kind: tell\n        show:\n          v: \"" + strings.Repeat("{item}", values) + "\"\n"
	}
	many := strings.Repeat("{a}", 84000)
	step := func(rest string) string { return head + "  - id: a\n" + rest }
	// Steps in a circle, each reading all the others.
	round := func(n int, step func(i int) string) string {
		var b strings.Builder
		b.WriteString(strings.Replace(head, "next: a", "next: s0", 1))
		for i := range n {
			fmt.Fprintf(&b, "  - id: s%d\n%s    next: s%d\n", i, step(i), (i+1)%n)
		}
		return b.String()
	}
	calls := strings.TrimSuffix(strings.Repeat("catalog retry, ", 80), ", ")
	cases := map[string]string{
		"long name 64 KB":                    long(64 << 10),
		"long name 256 KB":                   long(256<<10 - 1),
		"an each of itself, 40,000 values":   circle(1, 40000),
		"an each of itself, 3,000 parts":     circle(3000, 1),
		"an each of itself, 1,000 parts":     circle(1000, 100),
		"values under a long name":           step("    kind: tell\n    show:\n      " + strings.Repeat("k", 100000) + ": \"" + strings.Repeat("{x}", 48000) + "\"\n"),
		"84,000 values shown":                step("    kind: tell\n    show:\n      v: \"" + many + "\"\n"),
		"84,000 values in an action's input": step("    kind: action\n    command: portal people\n    with:\n      k: \"" + many + "\"\n"),
		"84,000 values in a flow's input":    step("    kind: flow\n    flow: own.b\n    with:\n      empty: \"" + many + "\"\n"),
		"84,000 values in a reason":          strings.Replace(step("    kind: answer\n    outcome: now\n    reason: \""+many+"\"\n"), "kind: hand", "kind: point\n    point: catalog.before-encode", 1),
		"a list of 36,000 values":            step("    kind: action\n    command: portal people\n    with:\n      k: [" + strings.TrimSuffix(strings.Repeat("\"{a}\", ", 36000), ", ") + "]\n"),
		"190 steps of 340 values": round(190, func(int) string {
			return "    kind: flow\n    flow: own.b\n    with:\n      empty: \"" + strings.Repeat("{a}{s0}", 170) + "\"\n"
		}),
		"190 scripts of 80 calls": round(190, func(int) string { return "    kind: script\n    calls: [" + calls + "]\n    code: x\n" }),
		"199 models asking one another": round(199, func(i int) string {
			return fmt.Sprintf("    kind: model\n    question: \"{s%d}\"\n    answer:\n      - name: k\n        type: text\n", (i+1)%199)
		}) + "  - id: a\n    kind: tell\n    show:\n      v: \"" + strings.Repeat("{s0}{s198}", 20000) + "\"\n",
		"a source past the size, 4 MB of it": head + strings.Repeat("  - id: a\n", 400000),
	}
	inst := shared(t).Installation
	for name, src := range cases {
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		begun := time.Now()
		if d, _, err := Parse(src); err == nil {
			Check(d, &inst)
		}
		took := time.Since(begun)
		runtime.ReadMemStats(&after)
		mb := (after.TotalAlloc - before.TotalAlloc) >> 20
		t.Logf("%-36s %4d KB %8v %4d MB", name, len(src)>>10, took.Round(time.Millisecond), mb)
		if took > 2*time.Second || mb > 100 {
			t.Errorf("%s: %v and %d MB", name, took, mb)
		}
	}
}
