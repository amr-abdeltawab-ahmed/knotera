package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"knotera/internal/model"
	"knotera/internal/repository"
)

// chain is webhook → if → http on the "true" port, with a second HTTP node on "false".
// extra is added to the first HTTP node, e.g. `, "max_attempts": 3`.
func chain(url, extra string) string {
	return fmt.Sprintf(`{"nodes": [
		{"id": "webhook_1", "type": "webhook", "name": "Start", "config": {}},
		{"id": "if_1", "type": "if", "name": "Large?", "config": {"condition": "trigger.body.amount > 100"}},
		{"id": "http_1", "type": "http", "name": "Notify", "config": {
			"method": "POST", "url": "%[1]s/{{ trigger.body.id }}",
			"headers": {"X-Order": "order {{ trigger.body.id }}"},
			"body": {"amount": "{{ trigger.body.amount }}", "large": "{{ nodes.if_1 }}"}} %[2]s},
		{"id": "http_2", "type": "http", "name": "Ignore", "config": {"method": "GET", "url": "%[1]s/small"}}
	], "edges": [
		{"id": "e1", "source": "webhook_1", "source_port": "main", "target": "if_1"},
		{"id": "e2", "source": "if_1", "source_port": "true", "target": "http_1"},
		{"id": "e3", "source": "if_1", "source_port": "false", "target": "http_2"}
	]}`, url, extra)
}

// activate saves and activates a new workflow and returns its webhook path.
func (c *client) activate(definition string) string {
	c.t.Helper()
	path, _ := c.createWorkflow()
	c.expect(201, "POST", path+"/versions", `{"base_version": 1, "definition": `+definition+`}`)
	workflow := decode(c.t, c.expect(200, "POST", path+"/activate", `{"version": 2}`))
	return strings.TrimPrefix(workflow["webhook_url"].(string), "http://knotera.test")
}

func (c *client) trigger(hook, body string, headers ...string) string {
	c.t.Helper()
	return decode(c.t, c.expect(202, "POST", hook, body, headers...))["execution_id"].(string)
}

// startWorker runs a worker until the test ends or stop is called.
func (c *client) startWorker() (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	jobs := c.newJobs()
	go func() { done <- jobs.Run(ctx) }()
	stop = sync.OnceFunc(func() {
		cancel()
		if err := <-done; err != nil {
			c.t.Error(err)
		}
	})
	c.t.Cleanup(stop)
	return stop
}

// finished waits for an execution and returns it with its nodes by ID.
func (c *client) finished(id string) (object, map[string]object) {
	c.t.Helper()
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		exec := decode(c.t, c.expect(200, "GET", "/api/executions/"+id, ""))
		if exec["finished_at"] == nil {
			continue
		}
		nodes := map[string]object{}
		list, _ := exec["nodes"].([]any) // absent if it never started
		for _, n := range list {
			nodes[n.(object)["node_id"].(string)] = n.(object)
		}
		return exec, nodes
	}
	c.t.Fatal("execution did not finish")
	return nil, nil
}

func (c *client) sql(statement string, args ...any) {
	c.t.Helper()
	if _, err := c.db.Exec(context.Background(), statement, args...); err != nil {
		c.t.Fatal(err)
	}
}

// target is an HTTP server that records requests.
type target struct {
	*httptest.Server
	mu       sync.Mutex
	requests []*http.Request
}

func newTarget(t *testing.T, handle func(w http.ResponseWriter, r *http.Request, count int)) *target {
	s := &target{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.requests = append(s.requests, r)
		count := len(s.requests)
		s.mu.Unlock()
		handle(w, r, count)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *target) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.requests)
}

func ok(w http.ResponseWriter, _ *http.Request, _ int) {
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprint(w, `{"done": true, "text": "a\u0000b"}`)
}

func TestExecution(t *testing.T) {
	t.Parallel()
	server := newTarget(t, ok)
	c := signedIn(t)
	hook := c.activate(chain(server.URL, ""))
	c.startWorker()

	id := c.trigger(hook+"?source=test", `{"id": 12345678, "amount": 150.5, "note": "a\u0000b"}`, "Authorization", "secret")
	exec, nodes := c.finished(id)
	if exec["status"] != "succeeded" || exec["version"] != 2.0 {
		t.Fatalf("unexpected execution: %v", exec)
	}
	for node, status := range map[string]string{"webhook_1": "succeeded", "if_1": "succeeded", "http_1": "succeeded", "http_2": "skipped"} {
		if nodes[node]["status"] != status {
			t.Errorf("%s: got %v, want %s", node, nodes[node]["status"], status)
		}
	}
	if len(server.requests) != 1 {
		t.Fatalf("got %d requests, want 1", len(server.requests))
	}
	request := server.requests[0]
	if request.URL.Path != "/12345678" || request.Header.Get("X-Order") != "order 12345678" || request.Header.Get("Idempotency-Key") != id+":http_1" {
		t.Errorf("unexpected request: %s %v", request.URL, request.Header)
	}
	if body := nodes["http_1"]["input"].(object)["body"].(object); body["amount"] != 150.5 || body["large"] != true {
		t.Errorf("templates must keep types: %v", body)
	}
	output := nodes["http_1"]["output"].(object)
	if output["status"] != 200.0 || output["body"].(object)["done"] != true {
		t.Errorf("unexpected output: %v", output)
	}
	if trigger := fmt.Sprint(nodes["webhook_1"]["output"]); strings.Contains(trigger, "secret") || !strings.Contains(trigger, "source:test") {
		t.Errorf("unexpected trigger data: %s", trigger)
	}

	_, nodes = c.finished(c.trigger(hook, `{"id": 1, "amount": 5}`))
	if nodes["http_1"]["status"] != "skipped" || nodes["http_2"]["status"] != "succeeded" {
		t.Errorf("wrong branch: %v", nodes)
	}

	exec, nodes = c.finished(c.trigger(hook, `{}`)) // nil > 100 is an error
	if exec["status"] != "failed" || nodes["if_1"]["status"] != "failed" || !strings.HasPrefix(exec["error"].(string), "Large?: Condition: a value it uses is missing") || strings.Contains(exec["error"].(string), "\n") {
		t.Errorf("unexpected failure: %v", exec["error"])
	}

	workflow := "/api/workflows/" + exec["workflow_id"].(string) + "/executions"
	if items := decode(t, c.expect(200, "GET", workflow+"?status=succeeded", ""))["items"].([]any); len(items) != 2 {
		t.Errorf("status filter returned %d items, want 2", len(items))
	}
}

func TestWebhook(t *testing.T) {
	t.Parallel()
	server := newTarget(t, ok)
	c := signedIn(t)
	hook := c.activate(chain(server.URL, ""))

	first := c.trigger(hook, `{"id": 1, "amount": 500}`, "Idempotency-Key", "a")
	if again := c.trigger(hook, `{"id": 1, "amount": 500}`, "Idempotency-Key", "a"); again != first {
		t.Error("a repeated idempotency key started another execution")
	}
	if other := c.trigger(hook, `{"id": 2, "amount": 500}`, "Idempotency-Key", "b"); other == first {
		t.Error("different keys must start different executions")
	}
	c.expect(202, "POST", hook, `{}`, "Sec-Fetch-Site", "cross-site")
	c.expect(415, "POST", hook, "a=b", "Content-Type", "application/x-www-form-urlencoded")
	c.expect(404, "POST", "/hooks/unknown", `{}`)

	path := "/api/workflows/" + decode(t, c.expect(200, "GET", "/api/workflows", ""))["items"].([]any)[0].(object)["id"].(string)
	regenerated := decode(t, c.expect(200, "POST", path+"/webhook-token", ""))["webhook_url"].(string)
	c.expect(404, "POST", hook, `{}`)
	hook = strings.TrimPrefix(regenerated, "http://knotera.test")
	c.expect(202, "POST", hook, `{}`)

	limited := false
	for range webhookBurst {
		limited = limited || c.do("POST", hook, `{}`).Code == 429
	}
	if !limited {
		t.Error("the webhook is not rate limited")
	}
	c.expect(200, "POST", path+"/deactivate", "")
	c.expect(404, "POST", hook, `{}`)
}

const webhookBurst = 121

func TestActivationNeedsValidWorkflow(t *testing.T) {
	t.Parallel()
	c := signedIn(t)
	path, _ := c.createWorkflow()
	c.expect(422, "POST", path+"/activate", `{"version": 1}`)
	c.expect(404, "POST", path+"/activate", `{"version": 7}`)
}

func TestVersionConsistency(t *testing.T) {
	t.Parallel()
	server := newTarget(t, ok)
	c := signedIn(t)
	hook := c.activate(chain(server.URL, ""))
	id := c.trigger(hook, `{"id": 1, "amount": 500}`)

	// Saving, and even publishing, a new version must not affect a queued execution.
	path := "/api/workflows/" + decode(t, c.expect(200, "GET", "/api/workflows", ""))["items"].([]any)[0].(object)["id"].(string)
	c.expect(201, "POST", path+"/versions", `{"base_version": 2, "definition": `+chain("http://127.0.0.1:1", "")+`}`)
	c.expect(200, "POST", path+"/activate", `{"version": 3}`)
	c.startWorker()
	if exec, _ := c.finished(id); exec["status"] != "succeeded" || exec["version"] != 2.0 {
		t.Errorf("unexpected execution: %v", exec)
	}
}

func TestRetries(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		extra    string
		handle   func(w http.ResponseWriter, r *http.Request, count int)
		status   string
		requests int
		err      string
	}{
		"succeeds on the third attempt": {`, "max_attempts": 3`, func(w http.ResponseWriter, r *http.Request, count int) {
			if count < 3 {
				w.WriteHeader(503)
			}
		}, "succeeded", 3, ""},
		"gives up": {`, "max_attempts": 2`, func(w http.ResponseWriter, _ *http.Request, _ int) { w.WriteHeader(500) },
			"failed", 2, "500"},
		"no retry by default": {"", func(w http.ResponseWriter, _ *http.Request, _ int) { w.WriteHeader(500) },
			"failed", 1, "500"},
		"no retry of a permanent error": {`, "max_attempts": 5`, func(w http.ResponseWriter, _ *http.Request, _ int) { w.WriteHeader(400) },
			"failed", 1, "400"},
		"times out": {`, "timeout_seconds": 1`, func(_ http.ResponseWriter, r *http.Request, _ int) {
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
		}, "failed", 1, "timed out after 1s"},
		"response is too large": {`, "max_attempts": 2`, func(w http.ResponseWriter, _ *http.Request, _ int) { w.Write(make([]byte, 1<<20+1)) },
			"failed", 1, "larger than 1 MiB"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			server := newTarget(t, test.handle)
			c := signedIn(t)
			hook := c.activate(chain(server.URL, test.extra))
			c.startWorker()
			exec, nodes := c.finished(c.trigger(hook, `{"id": 1, "amount": 500}`))
			if exec["status"] != test.status || server.count() != test.requests || nodes["http_1"]["attempt"] != float64(test.requests) {
				t.Errorf("status %v after %d requests, node %v", exec["status"], server.count(), nodes["http_1"])
			}
			if test.err != "" && !strings.Contains(fmt.Sprint(exec["error"]), test.err) {
				t.Errorf("error %q does not mention %q", exec["error"], test.err)
			}
		})
	}
}

// TestRecovery puts an execution in the state a dead worker leaves behind.
func TestRecovery(t *testing.T) {
	t.Parallel()
	const died = `UPDATE executions SET status = 'running', claim = 1, wake_at = now() - interval '1 minute' WHERE id = $1`
	const finishedNode = `INSERT INTO node_executions (execution_id, node_id, status, output, port, finished_at) VALUES ($1, $2, 'succeeded', $3, $4, now())`

	for name, test := range map[string]struct {
		extra    string
		prepare  func(c *client, id string)
		status   string
		requests int
		err      string
	}{
		"before any node": {"", func(*client, string) {}, "succeeded", 1, ""},
		"finished node is not repeated": {"", func(c *client, id string) {
			c.sql(finishedNode, id, "http_1", `{"status": 200}`, "main")
		}, "succeeded", 0, ""},
		"interrupted action without retries": {"", func(c *client, id string) {
			c.sql(`INSERT INTO node_executions (execution_id, node_id, status) VALUES ($1, 'http_1', 'running')`, id)
		}, "failed", 0, "interrupted"},
		"interrupted action with retries": {`, "max_attempts": 2`, func(c *client, id string) {
			c.sql(`INSERT INTO node_executions (execution_id, node_id, status) VALUES ($1, 'http_1', 'running')`, id)
		}, "succeeded", 1, ""},
		"interrupted action with no attempts left": {`, "max_attempts": 2`, func(c *client, id string) {
			c.sql(`INSERT INTO node_executions (execution_id, node_id, status, attempt) VALUES ($1, 'http_1', 'running', 2)`, id)
		}, "failed", 0, "interrupted"},
		"interrupted pure node": {"", func(c *client, id string) {
			c.sql(`DELETE FROM node_executions WHERE node_id = 'if_1'`)
			c.sql(`INSERT INTO node_executions (execution_id, node_id, status) VALUES ($1, 'if_1', 'running')`, id)
		}, "succeeded", 1, ""},
		"failed node, execution not marked": {"", func(c *client, id string) {
			c.sql(`INSERT INTO node_executions (execution_id, node_id, status, error, finished_at) VALUES ($1, 'http_1', 'failed', 'boom', now())`, id)
		}, "failed", 0, "boom"},
		"crashes repeatedly": {"", func(c *client, id string) {
			c.sql(`UPDATE executions SET recoveries = 3 WHERE id = $1`, id)
			c.sql(`INSERT INTO node_executions (execution_id, node_id, status) VALUES ($1, 'http_1', 'running')`, id)
		}, "failed", 0, "too many times"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			server := newTarget(t, ok)
			c := signedIn(t)
			id := c.trigger(c.activate(chain(server.URL, test.extra)), `{"id": 1, "amount": 500}`)
			c.sql(died, id)
			c.sql(finishedNode, id, "webhook_1", `{}`, "main")
			c.sql(finishedNode, id, "if_1", `true`, "true")
			test.prepare(c, id)

			c.startWorker() // sweeps immediately
			exec, nodes := c.finished(id)
			for id, n := range nodes {
				if n["finished_at"] == nil {
					t.Errorf("%s is still %v in a finished execution", id, n["status"])
				}
			}
			if exec["status"] != test.status || server.count() != test.requests {
				t.Errorf("got %v after %d requests, want %s after %d: %v", exec["status"], server.count(), test.status, test.requests, exec["error"])
			}
			if test.err != "" && !strings.Contains(fmt.Sprint(exec["error"]), test.err) {
				t.Errorf("error %q does not mention %q", exec["error"], test.err)
			}
		})
	}
}

func TestClaim(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := signedIn(t)
	id := c.trigger(c.activate(chain("http://127.0.0.1:1", "")), `{}`)
	executions := repository.NewExecutions(c.db)

	var winners atomic.Int32
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if _, err := executions.Claim(ctx, id); err == nil {
				winners.Add(1)
			} else if err != repository.ErrNotFound {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if winners.Load() != 1 {
		t.Fatalf("%d workers claimed the execution, want 1", winners.Load())
	}

	// Another worker takes over; the first must no longer be able to write.
	c.sql(`UPDATE executions SET wake_at = now() WHERE id = $1`, id)
	if exec, err := executions.Claim(ctx, id); err != nil || exec.Claim != 2 || exec.Recoveries != 1 {
		t.Fatalf("takeover failed: %+v, %v", exec, err)
	}
	node := model.NodeExecution{NodeID: "if_1", Status: model.Running, Attempt: 1}
	for name, err := range map[string]error{
		"heartbeat": executions.Heartbeat(ctx, id, 1),
		"save node": executions.SaveNode(ctx, id, 1, node),
		"finish":    executions.Finish(ctx, id, 1, model.Succeeded, nil),
	} {
		if err != repository.ErrLostClaim {
			t.Errorf("%s with a stale claim: got %v, want ErrLostClaim", name, err)
		}
	}
	if err := executions.SaveNode(ctx, id, 2, node); err != nil {
		t.Error(err)
	}
}
