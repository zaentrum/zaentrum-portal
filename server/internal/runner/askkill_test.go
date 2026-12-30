package runner

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The kill test with a question: whatever happens to the portal-api between any
// two writes, the question is put once, one answer counts and the log has it
// once.
func TestAQuestionEndedAnywhere(t *testing.T) {
	flow := strings.Replace(factsFlow, "    late: lt\n    next: t\n", "    late: lt\n    next: q\n"+
		"  - id: q\n    kind: ask\n    show:\n      n: \"{w.n}\"\n    yes: t\n    no: lt\n    late: lt\n", 1)
	endedAnywhere(t, flow, func(b *lab, id, waits string, title int) bool {
		switch waits {
		case forFact:
			b.publish(store.Fact{Name: "catalog.title.ready", Event: fmt.Sprintf("ready%d", title), Body: `{"n":7}`})
			return true
		case forPerson:
			out, _, err := b.st.Answer(context.Background(), id, "", true, "first")
			if err != nil {
				b.t.Fatal(err)
			}
			return out.Said
		}
		return false
	})
}
