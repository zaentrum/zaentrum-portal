package flow

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// The signs that are not seen, or turn what stands around them: a script could
// look like something else with one. The list is signs.json, a copy from
// zaentrum/schemas, which the portal's reader holds to too. The writer writes one
// only as an escape in quotes; a script that has one has a problem, and a remark
// can't have one.

//go:embed signs.json
var signsJSON []byte

var hiddenSigns = loadSigns(signsJSON)

// loadSigns reads the ranges, each "<from>" or "<from>-<to>" in hexadecimal.
func loadSigns(data []byte) [][2]rune {
	var list struct{ Hidden []string }
	if err := json.Unmarshal(data, &list); err != nil {
		panic(fmt.Sprintf("flow: signs.json: %v", err))
	}
	out := [][2]rune{}
	for _, r := range list.Hidden {
		from, to, ok := strings.Cut(r, "-")
		if !ok {
			to = from
		}
		a, errFrom := strconv.ParseInt(from, 16, 32)
		b, errTo := strconv.ParseInt(to, 16, 32)
		if errFrom != nil || errTo != nil || a > b {
			panic("flow: signs.json: no range: " + r)
		}
		out = append(out, [2]rune{rune(a), rune(b)})
	}
	return out
}

func hidden(c rune) bool {
	for _, r := range hiddenSigns {
		if c >= r[0] && c <= r[1] {
			return true
		}
	}
	return false
}

func hasHidden(s string) bool { return strings.IndexFunc(s, hidden) >= 0 }
