package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type object = map[string]any

func decode(t *testing.T, res *httptest.ResponseRecorder) object {
	t.Helper()
	var body object
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
		t.Fatalf("not a JSON object: %s", res.Body)
	}
	return body
}

func signedIn(t *testing.T, change ...func(*config)) *client {
	c := newApp(t, true, change...)
	c.expect(201, "POST", "/api/auth/register", credentials("ada@example.com", password))
	return c
}

func (c *client) createWorkflow() (path string, workflow object) {
	workflow = decode(c.t, c.expect(201, "POST", "/api/workflows", `{"name": "Orders"}`))
	return "/api/workflows/" + workflow["id"].(string), workflow
}

func TestWorkflowVersions(t *testing.T) {
	t.Parallel()
	c := signedIn(t)
	path, created := c.createWorkflow()
	if created["active_version"] != nil || created["latest_version"] != 1.0 {
		t.Errorf("unexpected new workflow: %v", created)
	}

	definition := `{"nodes":[{"id":"webhook_1","type":"webhook","name":"Start","position":{"x":1.5,"y":-2},"config":{"a":{"b":[1,null,"x\u0000y"]}},"max_attempts":3}],"edges":[]}`
	save := func(base int) string { return fmt.Sprintf(`{"base_version": %d, "definition": %s}`, base, definition) }

	codes := make([]int, 5)
	var wg sync.WaitGroup
	for i := range codes {
		other := *c
		wg.Go(func() { codes[i] = other.do("POST", path+"/versions", save(1)).Code })
	}
	wg.Wait()
	saved := 0
	for _, code := range codes {
		if code == 201 {
			saved++
		} else if code != 409 {
			t.Errorf("unexpected status %d", code)
		}
	}
	if saved != 1 {
		t.Errorf("%d concurrent saves succeeded, want 1: %v", saved, codes)
	}

	workflow := decode(t, c.expect(200, "GET", path, ""))
	got, _ := json.Marshal(workflow["definition"])
	want := object{}
	json.Unmarshal([]byte(strings.ReplaceAll(definition, `\u0000`, "")), &want)
	wanted, _ := json.Marshal(want)
	if string(got) != string(wanted) || workflow["latest_version"] != 2.0 {
		t.Errorf("got version %v: %s\nwant %s", workflow["latest_version"], got, wanted)
	}

	first := decode(t, c.expect(200, "GET", path+"/versions/1", ""))
	if nodes := first["definition"].(object)["nodes"].([]any); len(nodes) != 0 {
		t.Errorf("version 1 changed: %v", nodes)
	}
	if items := decode(t, c.expect(200, "GET", path+"/versions", ""))["items"].([]any); len(items) != 2 {
		t.Errorf("got %d versions, want 2", len(items))
	}
	c.expect(422, "POST", path+"/versions", `{"base_version": 2, "definition": {"nodes": [{"id": "Bad ID"}]}}`)
	c.expect(404, "GET", path+"/versions/99", "")
}

func TestWorkflowListAndChanges(t *testing.T) {
	t.Parallel()
	c := signedIn(t)
	if body := c.expect(200, "GET", "/api/workflows", "").Body.String(); !strings.Contains(body, `"items":[]`) {
		t.Errorf("an empty list must be [], got %s", body)
	}
	path, _ := c.createWorkflow()
	c.createWorkflow()
	c.createWorkflow()

	page := decode(t, c.expect(200, "GET", "/api/workflows?limit=2", ""))
	if len(page["items"].([]any)) != 2 || page["next_cursor"] == nil {
		t.Fatalf("unexpected first page: %v", page)
	}
	page = decode(t, c.expect(200, "GET", "/api/workflows?limit=2&cursor="+page["next_cursor"].(string), ""))
	if len(page["items"].([]any)) != 1 || page["next_cursor"] != nil {
		t.Errorf("unexpected last page: %v", page)
	}

	if w := decode(t, c.expect(200, "PATCH", path, `{"name": " Invoices "}`)); w["name"] != "Invoices" {
		t.Errorf("not renamed: %v", w["name"])
	}
	c.expect(422, "PATCH", path, `{"name": " "}`)
	c.expect(204, "DELETE", path, "")
	c.expect(404, "GET", path, "")
	c.expect(404, "GET", "/api/workflows/not-an-id", "")
}

func TestOwnership(t *testing.T) {
	t.Parallel()
	owner := signedIn(t)
	hook := owner.activate(chain("http://127.0.0.1:1", ""))
	id := decode(t, owner.expect(202, "POST", hook, `{}`))["execution_id"].(string)
	items := decode(t, owner.expect(200, "GET", "/api/workflows", ""))["items"].([]any)
	path := "/api/workflows/" + items[0].(object)["id"].(string)

	stranger := owner.other()
	stranger.expect(401, "GET", path, "")
	stranger.expect(201, "POST", "/api/auth/register", credentials("eve@example.com", password))
	for _, request := range [][3]string{
		{"GET", path, ""},
		{"PATCH", path, `{"name": "Mine"}`},
		{"DELETE", path, ""},
		{"GET", path + "/versions", ""},
		{"GET", path + "/versions/1", ""},
		{"POST", path + "/versions", `{"base_version": 2, "definition": {}}`},
		{"POST", path + "/activate", `{"version": 2}`},
		{"POST", path + "/deactivate", ""},
		{"POST", path + "/webhook-token", ""},
		{"GET", "/api/executions/" + id, ""},
	} {
		stranger.expect(404, request[0], request[1], request[2])
	}
	for _, list := range []string{"/api/workflows", path + "/executions"} {
		if items := decode(t, stranger.expect(200, "GET", list, ""))["items"].([]any); len(items) != 0 {
			t.Errorf("%s shows another user's data", list)
		}
	}
}
