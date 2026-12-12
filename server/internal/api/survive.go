package api

import (
	"fmt"
	"log"
	"runtime/debug"
	"sync"
)

// The loops portal-api runs beside the requests — the registration of chart
// addons, the sweeps of notices and alerts, the alerts' mail — and the
// goroutines a request starts — the reads of a page's rows, the setup
// checklist's — run where no handler's recovery reaches: a fault in one
// would end portal-api, and every loop and request with it. Each pass, and
// where a pass handles several addons, alerts or rows each of those, ends on
// a fault instead, which is logged, and the rest goes on.

// survived is deferred where one pass of such a loop, or one item of it,
// runs: a fault there ends that and is logged, naming what stopped.
func survived(what string) {
	if fault := recover(); fault != nil {
		sayFault(what, "the loop goes on", fault)
	}
}

// faultsSaid are the faults the log gave with their stack, by what stopped
// and the fault: a fault that lasts — every pass of a loop meeting it — is
// logged with its stack once and then on a short line. At most
// maxFaultsSaid are kept; past them every fault is a short line.
var faultsSaid = struct {
	sync.Mutex
	seen map[string]bool
}{seen: map[string]bool{}}

const maxFaultsSaid = 1000

// sayFault logs that what stopped on fault, and then what goes on: with the
// stack the first time, on a short line every time after.
func sayFault(what, then string, fault any) {
	said := fmt.Sprint(fault)
	key := what + "\x00" + said
	faultsSaid.Lock()
	again := faultsSaid.seen[key] || len(faultsSaid.seen) >= maxFaultsSaid
	if !again {
		faultsSaid.seen[key] = true
	}
	faultsSaid.Unlock()
	if again {
		log.Printf("%s stopped on the same fault again, and %s: %q", what, then, said)
		return
	}
	log.Printf("%s stopped on a fault, and %s: %q at %q", what, then, said, string(debug.Stack()))
}

// registrationFault is what a fault in one chart addon's registration
// counts as: that addon's registration error, which the admin reads.
type registrationFault struct{ fault string }

func (f *registrationFault) Error() string {
	return fmt.Sprintf("the registration stopped on a fault in portal-api, and is tried again on the next pass: %s", f.fault)
}
