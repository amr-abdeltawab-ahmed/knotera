package main

import (
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestLoop(t *testing.T) {
	t.Parallel()
	server := newTarget(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		if r.URL.Path == "/bad" {
			w.WriteHeader(400)
		}
	})
	c := signedIn(t)
	hook := c.activate(flow([]string{
		"start webhook",
		`each loop {"items": "{{ trigger.body.items }}"}`,
		`large filter {"condition": "nodes.each.item.amount > 10"}`,
		"send http " + post(server.URL+"/{{ nodes.each.item.name }}"),
		`pause delay {"amount": 0, "unit": "seconds"}`,
		"after http " + post(server.URL+"/after-{{ nodes.each.count }}"),
	}, "start:main>each", "each:item>large", "large:main>send", "send:main>pause", "each:done>after"))
	c.startWorker()
	paths := func() (list []string) {
		server.mu.Lock()
		defer server.mu.Unlock()
		for _, r := range server.requests {
			list = append(list, r.URL.Path)
		}
		server.requests = nil
		return list
	}

	id := c.trigger(hook, `{"items": [{"name": "a", "amount": 20}, {"name": "b", "amount": 5}, {"name": "c", "amount": 30}]}`)
	exec, nodes := c.finished(id)
	if got := paths(); exec["status"] != "succeeded" || !reflect.DeepEqual(got, []string{"/a", "/c", "/after-3"}) {
		t.Fatalf("%v %v, requests %v", exec["status"], exec["error"], got)
	}
	if exec["iterations"] != 3.0 || exec["iteration"] != 2.0 || nodes["each"]["port"] != "done" {
		t.Errorf("unexpected execution: %v", exec)
	}
	second := decode(t, c.expect(200, "GET", "/api/executions/"+id+"?iteration=1", ""))
	if text := fmt.Sprint(second["nodes"]); second["iteration"] != 1.0 || !strings.Contains(text, "skipped") || !strings.Contains(text, "after") {
		t.Errorf("unexpected second item: %v", second)
	}

	exec, _ = c.finished(c.trigger(hook, `{"items": []}`))
	if got := paths(); exec["status"] != "succeeded" || !reflect.DeepEqual(got, []string{"/after-0"}) {
		t.Errorf("empty list: %v, requests %v", exec["status"], got)
	}

	exec, nodes = c.finished(c.trigger(hook, `{"items": [{"name": "a", "amount": 20}, {"name": "bad", "amount": 20}, {"name": "c", "amount": 20}]}`))
	if got := paths(); exec["status"] != "failed" || !strings.Contains(exec["error"].(string), "item 2") || !reflect.DeepEqual(got, []string{"/a", "/bad"}) {
		t.Errorf("%v %v, requests %v", exec["status"], exec["error"], got)
	}
	if nodes["each"]["status"] != "failed" || nodes["send"]["status"] != "failed" {
		t.Errorf("the failed item is not shown: %v", nodes)
	}

	for body, message := range map[string]string{
		`{"items": "text"}`: "must be a list",
		`{"items": [` + strings.Repeat("1,", 1000) + `1]}`: "limit of 1000",
	} {
		if exec, _ := c.finished(c.trigger(hook, body)); exec["status"] != "failed" || !strings.Contains(exec["error"].(string), message) {
			t.Errorf("%s: %v %v", message, exec["status"], exec["error"])
		}
	}
}

// A worker stopped during the second of three items, after its first step.
func TestLoopRecovery(t *testing.T) {
	t.Parallel()
	server := newTarget(t, ok)
	c := signedIn(t)
	hook := c.activate(flow([]string{
		"start webhook",
		`each loop {"items": ["a", "b", "c"]}`,
		"first http " + post(server.URL+"/first-{{ nodes.each.item }}"),
		"second http " + post(server.URL+"/second-{{ nodes.each.item }}"),
	}, "start:main>each", "each:item>first", "first:main>second"))
	id := c.trigger(hook, `{}`)
	c.sql(`UPDATE executions SET status = 'running', claim = 1, wake_at = now() - interval '1 minute' WHERE id = $1`, id)
	c.sql(`INSERT INTO node_executions (execution_id, node_id, status, output, port, input, iteration) VALUES
		($1, 'start', 'succeeded', '{"body": {}}', 'main', NULL, -1),
		($1, 'each', 'running', NULL, NULL, '{"items": ["a", "b", "c"]}', -1),
		($1, 'first', 'succeeded', '{}', 'main', NULL, 0), ($1, 'second', 'succeeded', '{}', 'main', NULL, 0),
		($1, 'first', 'succeeded', '{}', 'main', NULL, 1)`, id)
	c.startWorker()

	exec, _ := c.finished(id)
	server.mu.Lock()
	defer server.mu.Unlock()
	var got []string
	keys := map[string]bool{}
	for _, r := range server.requests {
		got = append(got, r.URL.Path)
		keys[r.Header.Get("Idempotency-Key")] = true
	}
	if exec["status"] != "succeeded" || !reflect.DeepEqual(got, []string{"/second-b", "/first-c", "/second-c"}) || len(keys) != 3 {
		t.Errorf("%v %v, requests %v, %d keys", exec["status"], exec["error"], got, len(keys))
	}
}
