package api

import (
	"fmt"
	"log"
	"runtime/debug"
)

// The loops portal-api runs beside the requests — the registration of chart
// addons, the sweeps of notices and alerts, the alerts' mail — run in
// goroutines of their own, where no handler's recovery reaches: a fault in
// one would end portal-api, and every loop and request with it. Each pass,
// and where a pass handles several addons or alerts each of those, ends on
// a fault instead, which is logged with where it was, and the loop goes on.

// survived is deferred where one pass of such a loop, or one item of it,
// runs: a fault there ends that and is logged, naming what stopped.
func survived(what string) {
	if fault := recover(); fault != nil {
		log.Printf("%s stopped on a fault, and the loop goes on: %q at %q", what, fmt.Sprint(fault), string(debug.Stack()))
	}
}

// registrationFault is what a fault in one chart addon's registration
// counts as: that addon's registration error, which the admin reads.
type registrationFault struct{ fault string }

func (f *registrationFault) Error() string {
	return fmt.Sprintf("the registration stopped on a fault in portal-api, and is tried again on the next pass: %s", f.fault)
}
