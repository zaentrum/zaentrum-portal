package api

import (
	"context"
	"errors"
	"log"
	"slices"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/eventtap"
	"github.com/zaentrum/zaentrum-portal/server/internal/factbus"
	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The facts of the catalog as portal-api reads them for the runner: which are
// named now, and where the bus is (package factbus).

// How often the names of the facts and the topics are asked. Variables, so that
// a test is short.
var factLook, factAgain = 5 * time.Second, time.Minute

// newFactBus is the reading of the facts for this installation. wrote is told
// where new facts were written.
func (a *API) newFactBus(wrote func()) *factbus.Bus {
	brokers := eventtap.SplitBrokers(a.cfg.KafkaBrokers)
	tlsConfig, err := eventtap.MaybeTLS(a.cfg.KafkaCertDir)
	if err != nil {
		log.Printf("automations: the bus can't be signed in to, so no fact is read: %v", err)
		brokers = nil
	}
	names := &factNames{a: a, standing: map[int64][]string{}, running: map[string][]string{}}
	return factbus.New(factbus.Config{
		Brokers: brokers, TLS: tlsConfig, Prefix: a.cfg.KafkaTopicPrefix, Group: a.cfg.AutomationsGroup,
		Names: names.read,
		Write: func(ctx context.Context, facts []store.Fact) (n int, err error) {
			gated := a.runGate.Do(ctx, func(ctx context.Context) error {
				n, err = a.autos.AddFacts(ctx, facts)
				return nil
			})
			return n, errors.Join(gated, err)
		},
		Topics: func(ctx context.Context) (ids map[string]string, err error) {
			gated := a.runGate.Do(ctx, func(ctx context.Context) error {
				ids, err = a.autos.FactTopics(ctx)
				return nil
			})
			return ids, errors.Join(gated, err)
		},
		KeepTopic: func(ctx context.Context, topic, id string) (err error) {
			gated := a.runGate.Do(ctx, func(ctx context.Context) error {
				err = a.autos.KeepFactTopic(ctx, topic, id)
				return nil
			})
			return errors.Join(gated, err)
		},
		Wrote: wrote, Look: factLook, Again: factAgain,
	})
}

// factNames are the facts that the standing versions and the runs that go on
// name. A code is read once, and kept while something runs it.
type factNames struct {
	a *API
	// standing are the names by approval, running by the sum of a run's code.
	standing map[int64][]string
	running  map[string][]string
}

func (n *factNames) read(ctx context.Context) (out []string, err error) {
	gated := n.a.runGate.Do(ctx, func(ctx context.Context) error {
		out, err = n.named(ctx)
		return nil
	})
	return out, errors.Join(gated, err)
}

func (n *factNames) named(ctx context.Context) ([]string, error) {
	versions, _, err := n.a.autos.StandingVersions(ctx)
	if err != nil {
		return nil, err
	}
	sums, err := n.a.autos.OpenRunFlows(ctx)
	if err != nil {
		return nil, err
	}
	out := []string{}
	standing := map[int64][]string{}
	for _, v := range versions {
		names, known := n.standing[v.Approval]
		if !known {
			var code string
			err := n.a.autos.ReadAutomations(ctx, func(tx *store.AutomationTx) error {
				version, err := tx.Version(v.Name, v.Number)
				code = version.Code
				return err
			})
			switch {
			case errors.Is(err, store.ErrNotFound):
				continue // removed since
			case err != nil:
				return nil, err
			}
			names = factsNamed(code)
		}
		standing[v.Approval] = names
		out = append(out, names...)
	}
	running := map[string][]string{}
	for _, sum := range sums {
		names, known := n.running[sum]
		if !known {
			code, err := n.a.autos.RunFlowCode(ctx, sum)
			switch {
			case errors.Is(err, store.ErrNotFound):
				continue // its runs ended and are gone
			case err != nil:
				return nil, err
			}
			names = factsNamed(code)
		}
		running[sum] = names
		out = append(out, names...)
	}
	n.standing, n.running = standing, running
	slices.Sort(out)
	return slices.Compact(out), nil
}

// factsNamed are the facts a flow's starts and waits name; none of a code that
// can't be read.
func factsNamed(code string) []string {
	d, _, err := flow.Parse(code)
	if err != nil {
		return []string{}
	}
	out := []string{}
	for _, name := range flow.MayDo(d, nil).Facts {
		// A topic has no other name than one a fact may be declared with.
		if len(name) <= mostFactWord && declaredFactRule.MatchString(name) {
			out = append(out, name)
		}
	}
	return out
}
