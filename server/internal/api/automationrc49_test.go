package api

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/segmentio/kafka-go"
)

// A flow with a start by a fact, a wait for one and a question is published as
// the editor publishes it, and runs to its end over the broker: a fact starts
// it, another meets its wait, and an admin's yes ends it (R.C49).
func TestRC49AFlowOfAFactAndAQuestionIsPublishedAndRuns(t *testing.T) {
	at := os.Getenv("PORTAL_TEST_KAFKA_BROKERS")
	if at == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("PORTAL_TEST_KAFKA_BROKERS is not set in CI — the tests of the reading of the facts would skip")
		}
		t.Skip("no broker: PORTAL_TEST_KAFKA_BROKERS is not set")
	}
	defer func(look, again time.Duration) { factLook, factAgain = look, again }(factLook, factAgain)
	factLook, factAgain = 50*time.Millisecond, 50*time.Millisecond
	e := newAutoEnv(t)
	e.on = true
	e.catalog.serve(factsDescriptor(
		jsonMap{"name": "catalog.title.added", "label": "title added", "data": []string{"title"}},
		jsonMap{"name": "catalog.title.ready", "label": "title ready", "data": []string{"title"}}))
	e.start()
	unique := fmt.Sprintf("q%d", time.Now().UnixNano())
	e.api.cfg.KafkaBrokers, e.api.cfg.KafkaTopicPrefix, e.api.cfg.AutomationsGroup = at, unique+".", unique
	brokers := strings.Split(at, ",")
	added, ready := unique+".catalog.title.added", unique+".catalog.title.ready"
	res, err := (&kafka.Client{Addr: kafka.TCP(brokers...), Timeout: 20 * time.Second}).CreateTopics(context.Background(),
		&kafka.CreateTopicsRequest{Topics: []kafka.TopicConfig{{Topic: added, NumPartitions: 3, ReplicationFactor: 1},
			{Topic: ready, NumPartitions: 3, ReplicationFactor: 1}}})
	if err != nil || res.Errors[added] != nil || res.Errors[ready] != nil {
		t.Fatal(err, res)
	}
	send := func(topic, body string) {
		t.Helper()
		w := &kafka.Writer{Addr: kafka.TCP(brokers...), Topic: topic, BatchTimeout: 10 * time.Millisecond, RequiredAcks: kafka.RequireAll}
		defer w.Close()
		var err error
		for range 40 { // a topic just made may have no leader yet
			if err = w.WriteMessages(context.Background(), kafka.Message{Value: []byte(body)}); err == nil {
				return
			}
			time.Sleep(250 * time.Millisecond)
		}
		t.Fatal(err)
	}

	e.draft("all", "flow: 1\ntitle: all\n\nstarts:\n  - id: f\n    kind: fact\n    fact: catalog.title.added\n    next: w\n\n"+
		"steps:\n  - id: w\n    kind: wait\n    fact: catalog.title.ready\n    where:\n      itemId: \"{start.itemId}\"\n    next: q\n\n"+
		"  - id: q\n    kind: ask\n    show:\n      title: \"{start.title}\"\n    yes: t\n\n"+
		"  - id: t\n    kind: tell\n    show:\n      by: \"{q.by}\"\n")
	asked := e.must(200, "GET", "/automations/own.all/changes", nil)
	e.must(200, "POST", "/automations/own.all/publish", yes(asked))

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.api.RunRuns(ctx)
	}()
	defer func() {
		cancel()
		<-done
	}()
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(60 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("not %s", what)
			}
		}
	}
	holds := func(q string) func() bool {
		return func() bool {
			var ok bool
			if err := e.st.Pool().QueryRow(context.Background(), q).Scan(&ok); err != nil {
				t.Fatal(err)
			}
			return ok
		}
	}
	until("the topics are read", func() bool { return len(e.must(200, "GET", "/automations", nil)["factsAway"].([]any)) == 0 })
	stamp := func() string { return time.Now().UTC().Format(time.RFC3339Nano) }
	send(added, `{"eventId":"a1","occurredAt":"`+stamp()+`","itemId":"7","title":"one"}`)
	until("a run that waits for the fact", holds(`SELECT EXISTS (SELECT 1 FROM automation_runs WHERE automation = 'own.all' AND waits_for = 'fact')`))
	send(ready, `{"eventId":"r1","occurredAt":"`+stamp()+`","itemId":"7"}`)
	var question map[string]any
	until("a question is open", func() bool {
		open := e.must(200, "GET", "/automation-notices", nil)["questions"].([]any)
		if len(open) == 1 {
			question = open[0].(map[string]any)
		}
		return question != nil
	})
	id := question["run"].(string)
	e.must(200, "POST", "/automation-runs/"+id+"/answer", map[string]any{"step": question["path"], "yes": true})
	until("it ends", holds(`SELECT EXISTS (SELECT 1 FROM automation_runs WHERE automation = 'own.all' AND state = 'done')`))
}
