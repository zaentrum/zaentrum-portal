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

// A message on the bus becomes a run of the automation that starts by it, and a
// later one meets the wait of that run.
func TestAMessageOnTheBusStartsARunAndMeetsItsWait(t *testing.T) {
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
	e.start()
	unique := fmt.Sprintf("p%d", time.Now().UnixNano())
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
	standing(t, e, "own.fact", "flow: 1\ntitle: x\nstarts:\n  - id: f\n    kind: fact\n    fact: catalog.title.added\n    next: w\n"+
		"steps:\n  - id: w\n    kind: wait\n    fact: catalog.title.ready\n    where:\n      itemId: \"{start.itemId}\"\n")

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
	until := func(what string, q string, args ...any) {
		t.Helper()
		for end := time.Now().Add(60 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			var ok bool
			if err := e.st.Pool().QueryRow(context.Background(), q, args...).Scan(&ok); err != nil {
				t.Fatal(err)
			}
			if ok {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("not %s", what)
			}
		}
	}
	// Once the topics are read.
	for end := time.Now().Add(30 * time.Second); len(e.must(200, "GET", "/automations", nil)["factsAway"].([]any)) != 0; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the topics are away")
		}
	}
	stamp := func() string { return time.Now().UTC().Format(time.RFC3339Nano) }
	send(added, `{"eventId":"a1","occurredAt":"`+stamp()+`","itemId":"7","title":"one"}`)
	until("a run that waits", `SELECT EXISTS (SELECT 1 FROM automation_runs WHERE automation = 'own.fact' AND waits_for = 'fact')`)
	send(ready, `{"eventId":"r0","occurredAt":"`+stamp()+`","itemId":"8"}`)
	send(ready, `{"eventId":"r1","occurredAt":"`+stamp()+`","itemId":"7"}`)
	until("it ends", `SELECT EXISTS (SELECT 1 FROM automation_runs WHERE automation = 'own.fact' AND state = 'done')`)
	var id string
	if err := e.st.Pool().QueryRow(context.Background(), `SELECT id FROM automation_runs WHERE automation = 'own.fact'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	run := e.must(200, "GET", "/automation-runs/"+id, nil)
	if got := fmt.Sprint(run["fact"], run["about"], run["startKind"]); !strings.Contains(got, "eventId:a1") ||
		!strings.Contains(got, "name:catalog.title.added") || !strings.Contains(got, "itemId:7") || !strings.HasSuffix(got, "fact") {
		t.Errorf("the run says %s", got)
	}
	var met string
	if err := e.st.Pool().QueryRow(context.Background(), `SELECT entry::json->'fact'->>'eventId' FROM automation_run_log
		WHERE run = $1 AND kind = 'met'`, id).Scan(&met); err != nil || met != "r1" {
		t.Errorf("met by %q %v", met, err)
	}
}
