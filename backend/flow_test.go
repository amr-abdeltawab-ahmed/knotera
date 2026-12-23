package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"knotera/internal/model"
	"knotera/internal/repository"
)

// flow builds a definition from nodes as "id type {config}" and edges as "source:port>target".
func flow(nodes []string, edges ...string) string {
	def := object{}
	var list, links []object
	for _, n := range nodes {
		parts := strings.SplitN(n, " ", 3)
		config := json.RawMessage(`{}`)
		if len(parts) == 3 {
			config = json.RawMessage(parts[2])
		}
		list = append(list, object{"id": parts[0], "type": parts[1], "name": parts[0], "config": config})
	}
	for _, e := range edges {
		from, target, _ := strings.Cut(e, ">")
		source, port, _ := strings.Cut(from, ":")
		links = append(links, object{"id": e, "source": source, "source_port": port, "target": target})
	}
	def["nodes"], def["edges"] = list, links
	encoded, err := json.Marshal(def)
	if err != nil {
		panic(err)
	}
	return string(encoded)
}

func post(url string) string { return fmt.Sprintf(`{"method": "POST", "url": %q}`, url) }

func (c *client) onlyWorkflow() string {
	c.t.Helper()
	items := decode(c.t, c.expect(200, "GET", "/api/workflows", ""))["items"].([]any)
	return "/api/workflows/" + items[0].(object)["id"].(string)
}

func (c *client) waitFor(id string, status string) object {
	c.t.Helper()
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if exec := decode(c.t, c.expect(200, "GET", "/api/executions/"+id, "")); exec["status"] == status {
			return exec
		}
	}
	c.t.Fatalf("execution did not become %s", status)
	return nil
}

func TestLogicSteps(t *testing.T) {
	t.Parallel()
	c := signedIn(t)
	hook := c.activate(flow([]string{
		"start webhook",
		`kind switch {"value": "{{ trigger.body.kind }}", "case_1": "order", "case_2": "{{ trigger.body.second }}"}`,
		`large filter {"condition": "trigger.body.amount > 100"}`,
		`refund if {"condition": "true"}`,
		"joined merge",
		"after merge",
	}, "start:main>kind", "kind:case_1>large", "kind:case_2>refund", "large:main>joined", "refund:true>joined", "start:main>joined", "large:main>after"))
	c.startWorker()

	for body, want := range map[string]map[string]string{
		`{"kind": "order", "amount": 500}`:   {"large": "succeeded", "refund": "skipped", "joined": "succeeded", "after": "succeeded"},
		`{"kind": "order", "amount": 5}`:     {"large": "succeeded", "refund": "skipped", "joined": "succeeded", "after": "skipped"},
		`{"kind": "back", "second": "back"}`: {"large": "skipped", "refund": "succeeded", "joined": "succeeded", "after": "skipped"},
		`{"kind": "unknown"}`:                {"large": "skipped", "refund": "skipped", "joined": "succeeded", "after": "skipped"},
	} {
		exec, nodes := c.finished(c.trigger(hook, body))
		for id, status := range want {
			if nodes[id]["status"] != status {
				t.Errorf("%s: %s is %v, want %s (%v)", body, id, nodes[id]["status"], status, exec["error"])
			}
		}
		// Merge receives only the paths that were taken.
		_, hasLarge := nodes["joined"]["output"].(object)["large"]
		if wantLarge := strings.Contains(body, "500"); hasLarge != wantLarge {
			t.Errorf("%s: merged %v", body, nodes["joined"]["output"])
		}
	}
}

func TestDelaySurvivesRestart(t *testing.T) {
	t.Parallel()
	server := newTarget(t, ok)
	c := signedIn(t)
	hook := c.activate(flow([]string{
		"start webhook",
		`pause delay {"amount": "{{ trigger.body.wait }}", "unit": "seconds"}`,
		"late http " + post(server.URL+"/late"),
		"now http " + post(server.URL+"/now"),
	}, "start:main>pause", "pause:main>late", "start:main>now"))

	stop := c.startWorker()
	id := c.trigger(hook, `{"wait": 2}`)
	started := time.Now()
	c.waitFor(id, "waiting")
	if server.count() != 1 || server.requests[0].URL.Path != "/now" {
		t.Errorf("a delay must not hold up other paths: %d requests", server.count())
	}
	stop()
	c.startWorker()
	exec, nodes := c.finished(id)
	if waited := time.Since(started); exec["status"] != "succeeded" || waited < 2*time.Second {
		t.Errorf("%v after %s: %v", exec["status"], waited, exec["error"])
	}
	if server.count() != 2 || nodes["pause"]["status"] != "succeeded" {
		t.Errorf("%d requests, want 2; pause %v", server.count(), nodes["pause"])
	}
}

func TestCancel(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	server := newTarget(t, func(w http.ResponseWriter, r *http.Request, count int) {
		if r.URL.Path == "/slow" {
			<-release
		}
	})
	c := signedIn(t)
	waiting := c.activate(flow([]string{"start webhook", `pause delay {"amount": 1, "unit": "days"}`, "late http " + post(server.URL)}, "start:main>pause", "pause:main>late"))
	running := c.activate(flow([]string{"start webhook", "slow http " + post(server.URL+"/slow"), "late http " + post(server.URL)}, "start:main>slow", "slow:main>late"))
	queued := c.trigger(waiting, `{}`)
	c.expect(200, "POST", "/api/executions/"+queued+"/cancel", "")
	c.startWorker()

	id := c.trigger(waiting, `{}`)
	c.waitFor(id, "waiting")
	exec := decode(t, c.expect(200, "POST", "/api/executions/"+id+"/cancel", ""))
	if nodes := fmt.Sprint(exec["nodes"]); exec["status"] != "cancelled" || strings.Contains(nodes, "waiting") {
		t.Errorf("unexpected execution: %v", exec)
	}
	c.expect(409, "POST", "/api/executions/"+id+"/cancel", "")

	id = c.trigger(running, `{}`)
	for server.count() == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	c.expect(200, "POST", "/api/executions/"+id+"/cancel", "")
	close(release)
	time.Sleep(300 * time.Millisecond)
	exec, nodes := c.finished(id)
	if exec["status"] != "cancelled" || nodes["slow"]["status"] != "cancelled" || server.count() != 1 {
		t.Errorf("the execution went on after being cancelled: %v after %d requests", exec, server.count())
	}
	if exec, _ := c.finished(queued); exec["status"] != "cancelled" {
		t.Errorf("a cancelled execution ran: %v", exec)
	}
}

func TestRunAndRerun(t *testing.T) {
	t.Parallel()
	c := signedIn(t)
	path, _ := c.createWorkflow()
	run := func(body string) string {
		return decode(t, c.expect(202, "POST", path+"/run", body))["execution_id"].(string)
	}
	c.expect(422, "POST", path+"/run", `{}`)
	c.expect(201, "POST", path+"/versions", `{"base_version": 1, "definition": `+flow([]string{"start manual", `check if {"condition": "trigger.body.a == 1"}`}, "start:main>check")+`}`)
	if body := c.expect(422, "POST", path+"/activate", `{"version": 2}`).Body.String(); !strings.Contains(body, "Run") {
		t.Errorf("unhelpful message: %s", body)
	}
	c.startWorker()

	first := run(`{"data": {"a": 1}}`)
	exec, nodes := c.finished(first)
	if exec["trigger_type"] != "manual" || nodes["check"]["output"] != true {
		t.Errorf("unexpected execution: %v", exec)
	}
	if _, nodes := c.finished(run(`{}`)); nodes["check"]["output"] != false {
		t.Errorf("data must be optional: %v", nodes)
	}
	again := decode(t, c.expect(202, "POST", "/api/executions/"+first+"/rerun", ""))["execution_id"].(string)
	repeated, repeatedNodes := c.finished(again)
	if again == first || repeated["version"] != exec["version"] || !reflect.DeepEqual(repeatedNodes["start"]["output"], nodes["start"]["output"]) {
		t.Errorf("unexpected repetition: %v", repeated)
	}

	stranger := c.other()
	stranger.expect(201, "POST", "/api/auth/register", credentials("eve@example.com", password))
	stranger.expect(404, "POST", path+"/run", `{}`)
	stranger.expect(404, "POST", "/api/executions/"+first+"/rerun", "")
	stranger.expect(404, "POST", "/api/executions/"+first+"/cancel", "")
}

func TestScheduleFiresOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := signedIn(t)
	c.activate(flow([]string{`start schedule {"cron": "0 9 * * *", "timezone": "Europe/Berlin"}`}))
	path := c.onlyWorkflow()
	next := func() any { return decode(t, c.expect(200, "GET", path, ""))["next_run_at"] }
	if next() == nil {
		t.Fatal("an active schedule must have a next time")
	}
	c.sql(`UPDATE workflows SET next_run_at = '2026-01-01T08:00:00Z'`) // missed many times while offline

	executions := repository.NewExecutions(c.db)
	tomorrow := time.Now().Add(24 * time.Hour)
	var fired atomic.Int32
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			_, err := executions.FireSchedule(ctx, func(model.Definition) *time.Time { return &tomorrow })
			if err == nil {
				fired.Add(1)
			} else if !errors.Is(err, repository.ErrNotFound) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if fired.Load() != 1 {
		t.Errorf("fired %d times, want 1", fired.Load())
	}

	// The same through two complete workers. The first execution was not queued, so it needs the sweeper.
	c.sql(`UPDATE executions SET wake_at = now() - interval '1 minute'`)
	c.sql(`UPDATE workflows SET next_run_at = now()`)
	c.startWorker()
	c.startWorker()
	time.Sleep(2500 * time.Millisecond)
	items := decode(t, c.expect(200, "GET", path+"/executions", ""))["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("got %d executions, want 2", len(items))
	}
	exec, nodes := c.finished(items[1].(object)["id"].(string))
	if exec["trigger_type"] != "schedule" || nodes["start"]["output"].(object)["scheduled_at"] != "2026-01-01T08:00:00Z" {
		t.Errorf("unexpected execution: %v", exec)
	}
	if at, err := time.Parse(time.RFC3339, next().(string)); err != nil || !at.After(time.Now()) {
		t.Errorf("the next time was not updated: %v", next())
	}
	c.expect(200, "POST", path+"/deactivate", "")
	if next() != nil {
		t.Error("an inactive schedule must not have a next time")
	}
}

func TestOldExecutionsAreDeleted(t *testing.T) {
	t.Parallel()
	c := signedIn(t)
	hook := c.activate(flow([]string{"start webhook", `pause delay {"amount": 1, "unit": "days"}`}, "start:main>pause"))
	old, recent, unfinished := c.trigger(hook, `{}`), c.trigger(hook, `{}`), c.trigger(hook, `{}`)
	c.sql(`UPDATE executions SET created_at = now() - interval '9 days'`)
	const finish = `UPDATE executions SET status = 'succeeded', wake_at = NULL, finished_at = now() - $2 * interval '1 day' WHERE id = $1`
	c.sql(finish, old, 8)
	c.sql(finish, recent, 6)
	c.startWorker()
	c.waitFor(unfinished, "waiting")
	c.expect(404, "GET", "/api/executions/"+old, "")
	c.expect(200, "GET", "/api/executions/"+recent, "")
}
